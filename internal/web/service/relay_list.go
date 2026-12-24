package service

import (
	"crypto/ecdh"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strings"

	"github.com/google/uuid"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
)

type RelaySummary struct {
	SNI            string         `json:"sni,omitempty"`
	IPDunarRef     string         `json:"ipdunar_ref,omitempty"`
	Session        string         `json:"royal_session,omitempty"`
	IPType         string         `json:"ip_type,omitempty"`
	IPTypeOverride string         `json:"ip_type_override,omitempty"`
	IPTypeDetected string         `json:"ip_type_detected,omitempty"`
	NodeID         string         `json:"node_id"`
	Country        string         `json:"country"`
	ID             int            `json:"id"`
	Label          string         `json:"label"`
	Port           int            `json:"port"`
	Inbound        model.Protocol `json:"inbound"`
	Protocol       string         `json:"protocol"`
	Enabled        bool           `json:"enabled"`
}

var errRelayRead = errors.New("无法读取中转节点，请检查入站与路由配置")

func relayIPTypeOverride(choice string) (string, bool) {
	switch choice {
	case "", "auto":
		return "", true
	case "static", "dynamic":
		return choice, true
	default:
		return "", false
	}
}

// Recommend a type from the saved gateway and username. A measured exit
// cannot establish whether the provider will rotate it in the future.
func (r RelayRequest) ipTypes() (effective, override, detected string) {
	if r.Protocol == "direct" {
		return "", "", ""
	}
	if !r.validEndpoint() {
		return "unknown", "", ""
	}
	detected = "dynamic"
	if !r.royalGateway() {
		suffix := r.Username[strings.LastIndexByte(r.Username, '-')+1:]
		ip, _ := netip.ParseAddr(suffix)
		if strings.EqualFold(r.Host, "static.quanticdata.io") || net.ParseIP(r.Host) != nil || ip.Is4() {
			detected = "static"
		}
	}
	override, _ = relayIPTypeOverride(r.IPType)
	if override != "" {
		return override, override, detected
	}
	return detected, "", detected
}

// Only fetch credentials for a single requested inbound owned by this user.
func ReadRelays(userID, id int) (any, error) {
	if userID <= 0 || id < 0 {
		return nil, errRelayRead
	}
	raw, err := new(SettingService).GetXrayConfigTemplate()
	var cfg xray.Config
	if err != nil || json.Unmarshal([]byte(UnwrapXrayTemplateConfig(raw)), &cfg) != nil {
		return nil, errRelayRead
	}
	routes, err := parseStudioRoutes(&cfg)
	if err != nil {
		return nil, errRelayRead
	}
	protocols := routes.protocols
	targets := map[string]string{}
	for _, rule := range routes.rules {
		if protocols[rule.dest] == "blackhole" {
			continue
		}
		for _, tag := range rule.tags {
			if _, found := targets[tag]; !found {
				targets[tag] = rule.dest
			}
		}
	}
	db := studioDB()
	q := db.Where("user_id = ? AND node_id IS NULL AND (tag LIKE ? OR tag IN ? OR id IN (?))", userID, "in-relay-%", []string{"in-hk-direct", "in-server-direct"}, db.Model(&model.StudioBinding{}).Select("inbound"))
	if id > 0 {
		q = q.Where("id = ?", id)
	} else {
		q = q.Select("id", "stream_settings", "tag", "remark", "port", "protocol", "enable")
	}
	var rows []model.Inbound
	if q.Order("id DESC").Find(&rows).Error != nil {
		return nil, errRelayRead
	}
	bindings := map[int]model.StudioBinding{}
	var profileData profile
	if len(rows) > 0 {
		profileData, err = getProfile(db, userID)
		if err != nil {
			return nil, errRelayRead
		}
		ids := make([]int, 0, len(rows))
		for _, in := range rows {
			ids = append(ids, in.Id)
		}
		var owned []model.StudioBinding
		if db.Where("inbound IN ?", ids).Find(&owned).Error != nil {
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
		b, managed := bindings[in.Id]
		if managed && (b.Tag != in.Tag || !routes.validBinding(b)) {
			protocol = ""
		}
		outbound := RelayRequest{Protocol: protocol}
		if protocol == "http" || protocol == "socks" {
			outbound = routes.relayRequest(target)
			if managed && outbound.Protocol == relaySOCKS5H {
				protocol = relaySOCKS5H
			}
		}
		line := profileData.Lines[b.Node]
		if managed && line != nil {
			outbound.IPType = line.IPTypeOverride
		}
		if id == 0 {
			row := RelaySummary{ID: in.Id, Label: studioLabel(in), Port: in.Port, Inbound: in.Protocol, Protocol: protocol, Enabled: in.Enable}
			row.IPType, row.IPTypeOverride, row.IPTypeDetected = outbound.ipTypes()
			if managed {
				row.NodeID = b.Node
				if in.Protocol == model.VLESS && protocol != "" {
					var stream struct {
						RealitySettings struct{ ServerNames []string }
					}
					if json.Unmarshal([]byte(in.StreamSettings), &stream) == nil && len(stream.RealitySettings.ServerNames) == 1 {
						row.SNI = stream.RealitySettings.ServerNames[0]
					}
				}
				if line != nil {
					row.Country = line.Country
					row.Session = outbound.providerSession(line)
					if strings.HasPrefix(row.Session, "ipdunar:") {
						row.IPDunarRef, row.Session = row.Session, ""
					}
				}
			}
			list = append(list, row)
			continue
		}
		if protocol == "" || relayApplying(in.Id) {
			return nil, errRelayRead
		}
		result, err := studioCredentials(in)
		if err == nil {
			result.IPType, _, _ = outbound.ipTypes()
		}
		return result, err
	}
	if id > 0 {
		return nil, errRelayRead
	}
	return list, nil
}

func studioLabel(in model.Inbound) string {
	if strings.TrimSpace(in.Remark) == "" {
		return fmt.Sprintf("节点-%d", in.Id)
	}
	return in.Remark
}

func studioHost(host string) bool {
	return len(host) <= 253 && (net.ParseIP(host) != nil || relayHost.MatchString(host))
}

func studioCredentials(in model.Inbound) (RelayResult, error) {
	var settings struct {
		Method, Network, Password string
		Clients                   []model.Client
		Accounts                  []struct{ User, Pass string }
	}
	if in.Port < 1 || in.Port > 65535 || json.Unmarshal([]byte(in.Settings), &settings) != nil {
		return RelayResult{}, errRelayRead
	}
	result := RelayResult{Port: in.Port}
	switch in.Protocol {
	case model.Shadowsocks:
		if settings.Method != relaySSMethod || settings.Network != "tcp" || settings.Password != "" || len(settings.Clients) != 1 || settings.Clients[0].Password == "" {
			return RelayResult{}, errRelayRead
		}
		result.Method, result.Password = settings.Method, settings.Clients[0].Password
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
		if json.Unmarshal([]byte(in.StreamSettings), &stream) != nil || stream.Security != "reality" || (stream.Network != "tcp" && stream.Network != "raw") || len(settings.Clients) != 1 || settings.Clients[0].Flow != "xtls-rprx-vision" || in.DisableFlow {
			return RelayResult{}, errRelayRead
		}
		reality := stream.RealitySettings
		key, e := base64.RawURLEncoding.DecodeString(reality.PrivateKey)
		if e != nil || len(reality.ServerNames) == 0 || !studioHost(reality.ServerNames[0]) || len(reality.ShortIds) == 0 {
			return RelayResult{}, errRelayRead
		}
		// The subscription client requires a canonical UUID and a nonempty 1–8 byte Short ID.
		id, short := settings.Clients[0].ID, reality.ShortIds[0]
		if len(id) != 36 || uuid.Validate(id) != nil || len(short) == 0 || len(short) > 16 {
			return RelayResult{}, errRelayRead
		}
		if _, e := hex.DecodeString(short); e != nil {
			return RelayResult{}, errRelayRead
		}
		priv, e := ecdh.X25519().NewPrivateKey(key)
		if e != nil {
			return RelayResult{}, errRelayRead
		}
		result.PublicKey = base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes())
		result.UUID = id
		result.ShortID = short
		result.SNI = reality.ServerNames[0]
	default:
		return RelayResult{}, errRelayRead
	}
	return result, nil
}
