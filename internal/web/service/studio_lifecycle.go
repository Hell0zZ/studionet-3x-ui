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
var applyingRelayID atomic.Int64 // Creates are serialized by relayMutex.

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
	if relayApplying(in.Id) {
		return errRelayPending
	}
	var current model.StudioBinding
	if err := tx.Where("inbound = ? AND node = ? AND tag = ?", in.Id, binding.Node, in.Tag).Take(&current).Error; err != nil {
		return err
	}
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

// Apply the full managed configuration before confirming a manual switch.
func (s *InboundService) SetPanelInboundEnable(id int, enable bool) (bool, error) {
	b, err := studioBindingFor(database.GetDB(), id)
	if err != nil {
		return false, err
	}
	if b.Inbound == 0 {
		return s.SetInboundEnable(id, enable)
	}
	if relayApplying(id) {
		return false, errRelayPending
	}
	if _, err = s.SetInboundEnable(id, enable); err != nil {
		return false, err
	}
	core := new(XrayService)
	if !core.IsXrayRunning() && !enable {
		return false, nil
	}
	if err = core.RestartXray(false); err != nil {
		core.SetToNeedRestart()
		return false, errors.New("设置已保存，但内核应用失败，请刷新并检查 Xray 状态")
	}
	active := false
	if proc := currentXrayProcess(); proc != nil && proc.IsRunning() {
		if cfg := proc.GetConfig(); cfg != nil {
			for _, in := range cfg.InboundConfigs {
				if in.Tag == b.Tag {
					active = true
					break
				}
			}
		}
	}
	if active != enable {
		return false, errors.New("设置已保存，节点尚未生效，请检查内核和专属路由")
	}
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
