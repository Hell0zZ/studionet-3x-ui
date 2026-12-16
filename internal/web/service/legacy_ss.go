package service

import (
	"crypto/rand"
	"errors"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"gorm.io/gorm"
	"net"
)

type LegacyAccess struct {
	Port     int    `json:"port"`
	Password string `json:"password,omitempty"`
}

var errLegacy = errors.New("兼容入口未就绪，请检查节点状态或端口占用")

func LegacySS(owner int, node, action string, reload func() error) (LegacyAccess, error) {
	relayMutex.Lock()
	defer relayMutex.Unlock()
	var data LegacyAccess
	var changed bool
	write := func(op string) error {
		studioLock.Lock()
		defer studioLock.Unlock()
		return studioDB().Transaction(func(tx *gorm.DB) error {
			var b model.StudioBinding
			var in model.Inbound
			if owner <= 0 || node == "" || tx.First(&b, "node = ?", node).Error != nil || tx.First(&in, "id = ? AND user_id = ? AND tag = ? AND node_id IS NULL", b.Inbound, owner, b.Tag).Error != nil || in.Protocol != model.VLESS || relayApplying(in.Id) {
				return errLegacy
			}
			p, e := getProfile(tx, owner)
			if e != nil {
				return errLegacy
			}
			data = p.Legacy[node]
			g := gates[node]
			switch op {
			case "get", "enable":
				if data.Port != 0 {
					if g == nil || g.legacy == nil {
						data.Password = ""
						if op == "enable" {
							return errLegacy
						}
					}
					return nil
				}
				if op == "get" {
					return nil
				}
				if !in.Enable || g == nil {
					return errLegacy
				}
				l, e := net.Listen("tcp", ":0")
				if e != nil {
					return errLegacy
				}
				defer l.Close()
				port := l.Addr().(*net.TCPAddr).Port
				if clash, e := checkPortConflictTx(tx, &model.Inbound{Port: port, Protocol: model.Shadowsocks}, 0); e != nil || clash != nil {
					return errLegacy
				}
				for _, old := range p.Legacy {
					if old.Port == port {
						return errLegacy
					}
				}
				data = LegacyAccess{port, rand.Text()}
				if p.Legacy == nil {
					p.Legacy = make(map[string]LegacyAccess)
				}
				p.Legacy[node] = data
			case "disable":
				if data.Port == 0 {
					return nil
				}
				delete(p.Legacy, node)
				data = LegacyAccess{}
			default:
				return errLegacy
			}
			changed = true
			return saveProfile(tx, owner, p)
		})
	}
	if write(action) != nil {
		return LegacyAccess{}, errLegacy
	}
	if !changed {
		return data, nil
	}
	if action == "disable" {
		studioLock.Lock()
		if g := gates[node]; g != nil && g.legacy != nil {
			g.legacy.Close()
			g.legacy = nil
			g.setBlocked(true)
		}
		studioLock.Unlock()
	}
	err := reload()
	if action == "enable" {
		studioLock.Lock()
		g := gates[node]
		ok := g != nil && g.legacy != nil
		studioLock.Unlock()
		if err != nil || !ok {
			if write("disable") != nil || reload() != nil {
				return LegacyAccess{}, errors.New("兼容入口回滚失败，请检查 Xray 状态")
			}
			return LegacyAccess{}, errLegacy
		}
	}
	if err != nil {
		return LegacyAccess{}, errLegacy
	}
	return data, nil
}
