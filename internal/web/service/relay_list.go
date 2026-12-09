package service

import (
	"crypto/ecdh"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"

	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
)

type RelaySummary struct {
	NodeID   string         `json:"node_id"`
	Country  string         `json:"country"`
	ID       int            `json:"id"`
	Label    string         `json:"label"`
	Port     int            `json:"port"`
	Inbound  model.Protocol `json:"inbound"`
	Protocol string         `json:"protocol"`
	Enabled  bool           `json:"enabled"`
}

var errRelayRead = errors.New("无法读取中转节点，请检查入站与路由配置")

// Only fetch credentials for a single requested inbound owned by this user.
func ReadRelays(userID, id int) (any, error) {
	if userID <= 0 || id < 0 {
		return nil, errRelayRead
	}
	raw, err := new(SettingService).GetXrayConfigTemplate()
	var cfg struct {
		Outbounds []struct{ Tag, Protocol string }
		Routing   struct {
			Rules []struct {
				InboundTag  any
				OutboundTag string
			}
		}
	}
	if err != nil || json.Unmarshal([]byte(UnwrapXrayTemplateConfig(raw)), &cfg) != nil {
		return nil, errRelayRead
	}
	protocols := map[string]string{}
	for _, ob := range cfg.Outbounds {
		protocols[ob.Tag] = ob.Protocol
	}
	targets := map[string]string{}
	for _, rule := range cfg.Routing.Rules {
		for _, tag := range readInboundTags(rule.InboundTag) {
			if _, found := targets[tag]; !found {
				targets[tag] = rule.OutboundTag
			}
		}
	}
	q := database.GetDB().Where("user_id = ? AND node_id IS NULL AND (tag LIKE ? OR tag IN ?)", userID, "in-relay-%", []string{"in-hk-direct", "in-server-direct"})
	if id > 0 {
		q = q.Where("id = ?", id)
	} else {
		q = q.Select("id", "tag", "remark", "port", "protocol", "enable")
	}
	var rows []model.Inbound
	if q.Order("id DESC").Find(&rows).Error != nil {
		return nil, errRelayRead
	}
	bindings := map[int]model.StudioBinding{}
	var profileData profile
	if id == 0 && len(rows) > 0 {
		db := studioDB()
		profileData, err = getProfile(db, userID)
		if err != nil {
			return nil, errRelayRead
		}
		ids := make([]int, 0, len(rows))
		for _, in := range rows {
			ids = append(ids, in.Id)
		}
		var owned []model.StudioBinding
		if db.Select("inbound", "node", "tag").Where("inbound IN ?", ids).Find(&owned).Error != nil {
			return nil, errRelayRead
		}
		for _, b := range owned {
			bindings[b.Inbound] = b
		}
	}
	list := make([]RelaySummary, 0, len(rows))
	for _, in := range rows {
		target := targets[in.Tag]
		protocol := ""
		if (in.Tag == "in-hk-direct" || in.Tag == "in-server-direct") && target == "direct" && protocols[target] == "freedom" {
			protocol = "direct"
			if in.Tag == "in-hk-direct" && in.Remark == "香港直连" {
				in.Remark = "服务器直连"
			}
		} else if strings.HasPrefix(in.Tag, "in-relay-") && target == strings.TrimPrefix(in.Tag, "in-") && (protocols[target] == "socks" || protocols[target] == "http") {
			protocol = protocols[target]
		}
		if id == 0 {
			row := RelaySummary{ID: in.Id, Label: in.Remark, Port: in.Port, Inbound: in.Protocol, Protocol: protocol, Enabled: in.Enable}
			if b, ok := bindings[in.Id]; ok && b.Tag == in.Tag {
				row.NodeID = b.Node
				if l := profileData.Lines[b.Node]; l != nil {
					row.Country = l.Country
				}
			}
			list = append(list, row)
			continue
		}
		if protocol == "" {
			return nil, errRelayRead
		}
		return studioCredentials(in)

	}
	if id > 0 {
		return nil, errRelayRead
	}
	return list, nil
}

func studioCredentials(in model.Inbound) (RelayResult, error) {
	var settings struct {
		Clients  []model.Client
		Accounts []struct{ User, Pass string }
	}
	if json.Unmarshal([]byte(in.Settings), &settings) != nil {
		return RelayResult{}, errRelayRead
	}
	result := RelayResult{Port: in.Port}
	switch in.Protocol {
	case model.Mixed:
		if len(settings.Accounts) != 1 || settings.Accounts[0].Pass == "" {
			return RelayResult{}, errRelayRead
		}
		result.Username = settings.Accounts[0].User
		result.Password = settings.Accounts[0].Pass
	case model.VLESS:
		var stream struct {
			Security, Network string
			RealitySettings   struct {
				PrivateKey            string
				ServerNames, ShortIds []string
			}
		}
		if json.Unmarshal([]byte(in.StreamSettings), &stream) != nil || stream.Security != "reality" || (stream.Network != "tcp" && stream.Network != "raw") || len(settings.Clients) != 1 || settings.Clients[0].Flow != "xtls-rprx-vision" || settings.Clients[0].ID == "" {
			return RelayResult{}, errRelayRead
		}
		reality := stream.RealitySettings
		key, e := base64.RawURLEncoding.DecodeString(reality.PrivateKey)
		if e != nil || len(reality.ServerNames) == 0 || len(reality.ShortIds) == 0 {
			return RelayResult{}, errRelayRead
		}
		priv, e := ecdh.X25519().NewPrivateKey(key)
		if e != nil {
			return RelayResult{}, errRelayRead
		}
		result.PublicKey = base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes())
		result.UUID = settings.Clients[0].ID
		result.ShortID = reality.ShortIds[0]
		result.SNI = reality.ServerNames[0]
	default:
		return RelayResult{}, errRelayRead
	}
	return result, nil
}
