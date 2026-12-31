package service

import (
	"errors"
	"strings"
	"sync/atomic"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
	"gorm.io/gorm"
)

var errManagedRelay = errors.New("此入站由一键中转管理，请在「一键中转 → 节点管理」中编辑或删除")
var errRelayPending = errors.New("中转正在应用，请稍后刷新")
var applyingRelayID atomic.Int64 // Creates and upstream edits are serialized by relayMutex.

func relayApplying(id int) bool { return id > 0 && applyingRelayID.Load() == int64(id) }

func studioBindingFor(db *gorm.DB, id int) (model.StudioBinding, error) {
	var b model.StudioBinding
	err := db.Where("inbound = ?", id).Limit(1).Find(&b).Error
	return b, err
}

func requireUnmanagedInbound(db *gorm.DB, id int) error {
	b, err := studioBindingFor(db, id)
	if err != nil {
		return err
	}
	if b.Inbound != 0 {
		return errManagedRelay
	}
	return nil
}

// A failed profile write must also roll back the enable flag.
func resetStudioCheck(tx *gorm.DB, in *model.Inbound, binding model.StudioBinding) error {
	p, err := getProfile(tx, in.UserId)
	if err != nil {
		return err
	}
	line := p.Lines[binding.Node]
	if line == nil {
		line = &StudioLine{ID: binding.Node}
		p.Lines[binding.Node] = line
	}
	line.invalidateProbe()
	return saveProfile(tx, in.UserId, p)
}

// A retained listener is reusable only while its client, route and outbound
// still match the database. DNS-paused nodes keep their independent block.
func studioGateMatchesLocked(b model.StudioBinding) bool {
	g := gates[b.Node]
	if g == nil {
		return false
	}
	if proc := currentXrayProcess(); proc != nil {
		cfg := proc.GetConfig()
		if !proc.IsRunning() || cfg == nil {
			return false
		}
		found := false
		for _, live := range cfg.InboundConfigs {
			if live.Tag == b.Tag && live.StudioID == b.Node && live.StudioSocket == g.socket {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	db := studioDB()
	var in model.Inbound
	if db.First(&in, b.Inbound).Error != nil || !in.Enable {
		return false
	}
	p, err := getProfile(db, in.UserId)
	if err != nil {
		return false
	}
	items, err := p.studioItems(db, []model.Inbound{in}, true)
	return err == nil && len(items) == 1 && items[0].ID == b.Node && items[0].canProbe()
}

// Enter the writer before taking the lifecycle locks. Traffic maintenance
// itself may need the Xray lock, and Xray prepares listeners under studioLock.
func switchStudioInbound(b model.StudioBinding, enable bool, save func(*gorm.DB) error) (bool, error) {
	var needRestart bool
	err := submitTrafficWrite(func() error {
		if enable {
			// A restart in progress may have built its config while this node
			// was off. Wait for its final listener set before deciding to reuse.
			lock.Lock()
			defer lock.Unlock()
		}
		studioLock.Lock()
		defer studioLock.Unlock()
		if relayApplying(b.Inbound) {
			return errRelayPending
		}
		if err := studioDB().Transaction(func(tx *gorm.DB) error {
			if err := database.LockPostgresWriter(tx); err != nil {
				return err
			}
			var current model.StudioBinding
			if err := tx.Where("inbound = ? AND node = ? AND tag = ?", b.Inbound, b.Node, b.Tag).Take(&current).Error; err != nil {
				return err
			}
			return save(tx)
		}); err != nil {
			return err
		}
		needRestart = gates[b.Node] == nil || enable && !studioGateMatchesLocked(b)
		setStudioNodeDisabledLocked(b.Node, !enable || needRestart)
		InvalidateStudioEvents()
		return nil
	})
	return needRestart, err
}

// Disabling a managed node never needs to replace Xray. Only an enable
// without a matching retained listener needs the full configuration.
func (s *InboundService) SetPanelInboundEnable(id int, enable bool) (bool, error) {
	b, err := studioBindingFor(database.GetDB(), id)
	if err != nil {
		return false, err
	}
	needRestart, err := s.setInboundEnable(id, enable, b)
	if err != nil || b.Inbound == 0 {
		return needRestart, err
	}
	if !enable || !needRestart {
		return false, nil
	}
	core := new(XrayService)
	if err = core.RestartXray(false); err != nil {
		core.SetToNeedRestart()
		return false, errors.New("设置已保存，但内核应用失败，请刷新并检查 Xray 状态")
	}
	studioLock.Lock()
	defer studioLock.Unlock()
	if !studioGateMatchesLocked(b) {
		return false, errors.New("设置已保存，节点尚未生效，请检查内核和专属路由")
	}
	setStudioNodeDisabledLocked(b.Node, false)
	InvalidateStudioEvents()
	return false, nil
}

// Hot apply adds listeners before replacing routes. Never expose that window for a relay.
func studioRequiresRestart(oldCfg, newCfg *xray.Config, d *xray.HotDiff) bool {
	if d.RoutingConfig == nil && len(d.RemovedOutboundTags) == 0 && len(d.AddedOutbounds) == 0 && len(d.AddedInbounds) == 0 && len(d.RemovedInboundTags) == 0 {
		return false
	}
	for _, cfg := range []*xray.Config{oldCfg, newCfg} {
		if cfg == nil {
			continue
		}
		for _, in := range cfg.InboundConfigs {
			if strings.HasPrefix(in.Tag, "in-relay-") || in.Tag == "in-server-direct" || in.Tag == "in-hk-direct" {
				return true
			}
		}
	}
	return false
}
