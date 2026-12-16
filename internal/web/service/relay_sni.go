package service

import (
	"encoding/json"
	"errors"
	"slices"

	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"gorm.io/gorm"
)

type RelaySNIChange struct {
	Node    string `form:"node"`
	Current string `form:"current"`
	Next    string `form:"next"`
}

var errSNIChange = errors.New("节点或域名已变化，请刷新后重试")

// Only modify a managed single-name REALITY inbound. Keep all keys, client settings and routing intact.
func (r RelaySNIChange) Apply(owner int, apply func() error) error {
	if owner <= 0 || r.Node == "" || r.Current == "" || r.Current == r.Next || !slices.Contains(relaySNIs[:], r.Next) {
		return errSNIChange
	}
	relayMutex.Lock()
	defer relayMutex.Unlock()
	var in model.Inbound
	var updated string
	write := func(rollback bool) error {
		studioLock.Lock()
		defer studioLock.Unlock()
		return studioDB().Transaction(func(tx *gorm.DB) error {
			var b model.StudioBinding
			if tx.First(&b, "node = ?", r.Node).Error != nil {
				return errSNIChange
			}
			if !rollback {
				if tx.First(&in, "id = ? AND user_id = ? AND tag = ? AND node_id IS NULL", b.Inbound, owner, b.Tag).Error != nil || in.Protocol != model.VLESS || relayApplying(in.Id) {
					return errSNIChange
				}
				cred, err := studioCredentials(in)
				if err != nil || cred.SNI != r.Current {
					return errSNIChange
				}
				var stream map[string]any
				if json.Unmarshal([]byte(in.StreamSettings), &stream) != nil {
					return errSNIChange
				}
				reality, ok := stream["realitySettings"].(map[string]any)
				if !ok {
					return errSNIChange
				}
				names, _ := reality["serverNames"].([]any)
				if len(names) != 1 || names[0] != r.Current {
					return errSNIChange
				}
				settings, ok := reality["settings"].(map[string]any)
				if !ok {
					return errSNIChange
				}
				reality["target"] = r.Next + ":443"
				delete(reality, "dest")
				reality["serverNames"] = []string{r.Next}
				settings["serverName"] = r.Next
				data, err := json.Marshal(stream)
				if err != nil {
					return errSNIChange
				}
				updated = string(data)
			}
			from, to := in.StreamSettings, updated
			if rollback {
				from, to = to, from
			}
			q := tx.Model(&model.Inbound{}).Where("id = ? AND user_id = ? AND tag = ? AND stream_settings = ?", in.Id, owner, b.Tag, from).Update("stream_settings", to)
			if q.Error != nil || q.RowsAffected != 1 {
				return errSNIChange
			}
			return nil
		})
	}
	invalidate := func() { InvalidateInboundSettingsCache(in.Id); InvalidateInboundMeta(in.Id); InvalidateSubData() }
	if err := write(false); err != nil {
		return err
	}
	invalidate()
	if apply == nil || apply() == nil {
		return nil
	}
	if write(true) != nil {
		return errors.New("应用失败，节点配置已变化，请检查运行状态")
	}
	invalidate()
	if apply() != nil {
		return errors.New("原域名已恢复，请检查 Xray 运行状态")
	}
	return errors.New("无法应用新域名，已恢复原配置")
}
