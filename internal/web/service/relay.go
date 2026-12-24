package service

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/google/uuid"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

var relayCountries = []string{"US", "ID", "GB", "VN", "TH", "MY", "PH", "ES", "MX", "DE", "FR", "IT", "BR", "JP", "SG", "AT", "BE", "NL", "PL", "PT"}
var exitCountry = regexp.MustCompile("^(" + strings.Join(relayCountries, "|") + ")$")

type RelayRequest struct {
	Provider string `form:"provider"`
	IPType   string `form:"ip_type" json:"ip_type"`
	Country  string `form:"country"`
	Inbound  string `form:"inbound"`
	Label    string `form:"label"`
	Protocol string `form:"protocol"`
	Host     string `form:"host"`
	Port     int    `form:"port"`
	Username string `form:"username"`
	Password string `form:"password"`
}
type RelayResult struct {
	Method    string `json:"method,omitempty"`
	UUID      string `json:"uuid,omitempty"`
	PublicKey string `json:"publicKey,omitempty"`
	ShortID   string `json:"shortId,omitempty"`
	SNI       string `json:"sni,omitempty"`
	IPType    string `json:"ip_type,omitempty"`
	Port      int    `json:"port"`
	Username  string `json:"username"`
	Password  string `json:"password"`
	Running   bool   `json:"running"`
}

var relayMutex sync.Mutex

const relaySOCKS5H = "socks5h"
const relaySSMethod = "aes-128-gcm"
const defaultRelaySNI = "www.apple.com"

var relaySNIs = [...]string{
	defaultRelaySNI,
	"www.intel.com",
	"www.adobe.com",
	"www.python.org",
	"www.kernel.org",
	"www.mozilla.org",
	"www.cisco.com",
	"www.microsoft.com",
}

var relayLabel = regexp.MustCompile(`^[\pL\pN_.-]{1,64}$`)
var relayHost = regexp.MustCompile(`^([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)*[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
var errRelayDuplicate = errors.New("标签已存在，请更换标签")
var errRelayDirect = errors.New("请先恢复名为 direct 的 freedom 直连出站")
var errRelayRemoteDNS = errors.New("SOCKS5H 需要 Xray 路由的域名策略为 AsIs，请先检查路由设置")
var errRelaySave = errors.New("中转创建失败，请检查配置和可用端口")

func (r RelayRequest) valid() bool {
	if override, ok := relayIPTypeOverride(r.IPType); !ok || (r.Protocol == "direct" && override != "") {
		return false
	}
	switch r.Provider {
	case "", "generic":
	case "ipdunar":
		if r.Port != 7777 || (!strings.EqualFold(r.Host, "as.ipdunar.com") && !strings.EqualFold(r.Host, "gate.ipdunar.com")) {
			return false
		}
	case "iproyal":
		if !r.royalGateway() || (strings.Contains(r.Password, "_session-") && r.RoyalSession() == "") {
			return false
		}
	default:
		return false
	}
	if !relayLabel.MatchString(r.Label) || (r.Inbound != "" && r.Inbound != string(model.VLESS) && r.Inbound != string(model.Shadowsocks)) {
		return false
	}
	if r.Protocol == "direct" {
		return r.Country == "" && r.Host == "" && r.Username == "" && r.Password == "" && r.Port == 0
	}
	return exitCountry.MatchString(r.Country) && r.validEndpoint()
}

func (r RelayRequest) validEndpoint() bool {
	return (r.Protocol == "socks" || r.Protocol == relaySOCKS5H || r.Protocol == "http") && r.Port > 0 && r.Port <= 65535 && studioHost(r.Host) &&
		len(r.Username) > 0 && len(r.Username) <= 255 && len(r.Password) > 0 && len(r.Password) <= 255 &&
		!strings.ContainsFunc(r.Username, unicode.IsControl) && !strings.ContainsFunc(r.Password, unicode.IsControl) && !strings.Contains(r.Username, ":")
}

func (r RelayRequest) outbound(tag string) json.RawMessage {
	server := map[string]any{"address": r.Host, "port": r.Port, "users": []any{map[string]string{"user": r.Username, "pass": r.Password}}}
	ob := map[string]any{"tag": tag, "protocol": r.Protocol, "settings": map[string]any{"servers": []any{server}}}
	// SOCKS5H is a client policy, not a separate Xray wire protocol.
	// Keep the explicit strategy in the verified outbound so edits, reloads
	// and session rotations retain it without changing existing SOCKS nodes.
	if r.Protocol == relaySOCKS5H {
		ob["protocol"] = "socks"
		ob["targetStrategy"] = "AsIs"
	}
	out, _ := json.Marshal(ob)
	return out
}

func (r RelayRequest) template(raw, tag string) (string, error) {
	var cfg map[string]any
	raw = UnwrapXrayTemplateConfig(raw)
	var template xray.Config
	if json.Unmarshal([]byte(raw), &template) != nil {
		return "", errRelaySave
	}
	routes, err := parseStudioRoutes(&template)
	if err != nil {
		return "", errRelaySave
	}
	if r.Protocol == relaySOCKS5H && routes.preResolve {
		return "", errRelayRemoteDNS
	}
	if routes.reserved["in-"+tag] || routes.reserved[tag] || routes.reserved[studioDeny] {
		return "", errRelayDuplicate
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	if dec.Decode(&cfg) != nil {
		return "", errRelaySave
	}
	out, ok := cfg["outbounds"].([]any)
	if !ok || len(out) == 0 {
		return "", errRelaySave
	}

	direct := routes.protocols["direct"] == "freedom"
	for _, item := range out {
		ob, _ := item.(map[string]any)

		if ob["tag"] == tag || ob["tag"] == studioDeny {
			return "", errRelayDuplicate
		}
	}
	routing, ok := cfg["routing"].(map[string]any)
	if routing == nil && cfg["routing"] == nil {
		routing = map[string]any{}
		cfg["routing"] = routing
	} else if !ok {
		return "", errRelaySave
	}
	rules, ok := routing["rules"].([]any)
	if !ok && routing["rules"] != nil {
		return "", errRelaySave
	}
	destination := tag
	if r.Protocol == "direct" {
		if !direct {
			return "", errRelayDirect
		}
		destination = "direct"
	} else {
		// Validate the new outbound independently of geodata used by existing rules.
		outbound := r.outbound(tag)
		if xray.ValidateOutboundConfig(outbound) != nil {
			return "", errRelaySave
		}
		cfg["outbounds"] = append(out, outbound)
	}
	// Keep explicit inbound rules and leading block rules ahead of the relay.
	// A general direct/proxy rule must not capture the new inbound.
	pos := len(rules)
	for i, item := range rules {
		rule, _ := item.(map[string]any)
		tags := readInboundTags(rule["inboundTag"])
		dest, _ := rule["outboundTag"].(string)
		if slices.Contains(tags, "in-"+tag) || dest == tag {
			return "", errRelayDuplicate
		}
		if len(tags) != 0 || rule["enabled"] == false {
			continue
		}
		protocol, exists := routes.protocols[dest]
		// A dangling legacy "blocked" rule must never be bypassed. The
		// transactional validation below rejects it until its handler exists.
		if protocol == "blackhole" || (!exists && dest == "blocked") {
			if pos != len(rules) {
				return "", errRelaySave
			}
		} else if pos == len(rules) {
			pos = i
		}
	}
	routing["rules"] = slices.Insert(rules, pos, any(map[string]any{"type": "field", "inboundTag": []string{"in-" + tag}, "outboundTag": destination}))
	b, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func (r RelayRequest) configureInbound(in *model.Inbound, result *RelayResult) (model.Client, error) {
	// Both protocols have a panel client record. Only VLESS uses the client ID on the wire.
	client := model.Client{ID: uuid.NewString(), Email: "relay-" + rand.Text()[:12], Enable: true, SubID: rand.Text()}
	if r.Inbound == string(model.Shadowsocks) {
		client.Password = rand.Text()[:26] // StudioNet v1 uses exactly 26 base32 characters.
		result.Method, result.Password = relaySSMethod, client.Password
		settings, _ := json.Marshal(map[string]any{"method": relaySSMethod, "network": "tcp", "clients": []model.Client{client}})
		in.Protocol = model.Shadowsocks
		in.Settings = string(settings)
		in.StreamSettings = `{"network":"tcp","security":"none"}`
		return client, nil
	}
	realityKey, e := ecdh.X25519().GenerateKey(rand.Reader)
	if e != nil {
		return model.Client{}, errRelaySave
	}
	var sid [8]byte
	rand.Read(sid[:])
	result.ShortID = hex.EncodeToString(sid[:])
	result.PublicKey = base64.RawURLEncoding.EncodeToString(realityKey.PublicKey().Bytes())
	result.UUID = client.ID
	result.SNI = defaultRelaySNI
	client.Flow = "xtls-rprx-vision"
	settings, _ := json.Marshal(map[string]any{"clients": []model.Client{client}, "decryption": "none", "encryption": "none"})
	reality := map[string]any{"target": result.SNI + ":443", "serverNames": []string{result.SNI}, "privateKey": base64.RawURLEncoding.EncodeToString(realityKey.Bytes()), "shortIds": []string{result.ShortID}, "settings": map[string]string{"publicKey": result.PublicKey, "fingerprint": "chrome", "serverName": result.SNI, "spiderX": "/"}}
	stream, _ := json.Marshal(map[string]any{"network": "tcp", "security": "reality", "realitySettings": reality})
	in.Protocol = model.VLESS
	in.Settings = string(settings)
	in.StreamSettings = string(stream)
	return client, nil
}

// Serialize through runtime reconciliation. Never include proxy credentials in errors or SQL logs.
func (r RelayRequest) Create(userID int, apply func() error) (*RelayResult, error) {
	if r.Protocol == "direct" {
		r.Label = "服务器直连"
	}
	if userID <= 0 || !r.valid() {
		return nil, errors.New("请检查标签、出口国家、协议、代理地址和凭据")
	}
	relayMutex.Lock()
	defer relayMutex.Unlock()
	const key = "xrayTemplateConfig"
	tag := "relay-" + r.Label
	if r.Protocol == "direct" {
		tag = "server-direct"
	}
	result := &RelayResult{Running: apply != nil}
	result.IPType, _, _ = r.ipTypes()
	in := model.Inbound{UserId: userID, Remark: r.Label, Tag: "in-" + tag, Enable: true, Sniffing: `{"enabled":false}`}
	defer func() { applyingRelayID.Store(0) }()
	client, err := r.configureInbound(&in, result)
	if err != nil {
		return nil, err
	}
	db := database.GetDB().Session(&gorm.Session{Logger: logger.Discard})
	var old model.Setting
	var createdClient model.ClientRecord
	var next string
	var rolledBackNode string
	var missing bool
	invalidate := func() { InvalidateSettingKey(key); InvalidateSubData(); InvalidateAllInboundMeta() }
	transaction := func(fn func(*gorm.DB) error) error {
		studioLock.Lock()
		defer studioLock.Unlock()
		err := db.Transaction(fn)
		if err == nil && rolledBackNode != "" {
			retireStudioNodeLocked(rolledBackNode)
		}
		return err
	}
	err = transaction(func(tx *gorm.DB) error {
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("key = ?", key).First(&old).Error
		missing = database.IsNotFound(err)
		if missing {
			old.Value = defaultValueMap[key]
		} else if err != nil {
			return err
		}
		next, err = r.template(old.Value, tag)
		if err != nil {
			return err
		}
		var count int64
		tags := []string{in.Tag}
		if r.Protocol == "direct" {
			tags = append(tags, "in-hk-direct")
		}
		if err = tx.Model(&model.Inbound{}).Where("tag IN ? OR remark = ?", tags, r.Label).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return errRelayDuplicate
		}
		for range 10 {
			l, e := net.Listen("tcp", ":0")
			if e != nil {
				return e
			}
			in.Port = l.Addr().(*net.TCPAddr).Port
			conflict, e := checkPortConflictTx(tx, &in, 0)
			l.Close()
			if e != nil {
				return e
			}
			if conflict != nil {
				continue
			}
			if e = validateInboundBuildInput(&in); e != nil {
				return e
			}
			if e = tx.Create(&in).Error; e != nil {
				return e
			}

			applyingRelayID.Store(int64(in.Id))
			if e = new(InboundService).AddClientStat(tx, in.Id, &client); e != nil {
				return e
			}
			if e = new(ClientService).SyncInbound(tx, in.Id, []model.Client{client}); e != nil {
				return e
			}
			if e = bindStudio(tx, in, client.Email, next, r); e != nil {
				return e
			}
			if e = validateStudioTemplate(tx, next); e != nil {
				return e
			}
			if apply != nil {
				if e = tx.Model(&model.Inbound{}).Where("id = ?", in.Id).Select("snapshot_revision").Scan(&in.SnapshotRevision).Error; e != nil || in.SnapshotRevision == "" {
					return errRelaySave
				}
				if e = tx.Select("id", "snapshot_revision").First(&createdClient, "email = ? AND uuid = ?", client.Email, client.ID).Error; e != nil || createdClient.SnapshotRevision == "" {
					return errRelaySave
				}
			}
			return saveSettingOn(tx, key, next)
		}
		return errRelaySave
	})
	if err != nil {
		if errors.Is(err, errRelayRemoteDNS) {
			return nil, errRelayRemoteDNS
		}
		if errors.Is(err, errRelayDirect) {
			return nil, errRelayDirect
		}
		if errors.Is(err, errRelayDuplicate) {
			if r.Protocol == "direct" {
				return nil, errors.New("服务器直连已存在，请在入站列表查看")
			}
			return nil, errRelayDuplicate
		}
		return nil, errRelaySave
	}
	invalidate()
	result.Port = in.Port
	if apply != nil && apply() != nil {
		// Do not overwrite edits made by a different settings writer during reload.
		err = transaction(func(tx *gorm.DB) error {
			q := tx.Where("key = ? AND value = ?", key, next)
			var update *gorm.DB
			if missing {
				update = q.Delete(&model.Setting{})
			} else {
				update = q.Model(&model.Setting{}).Update("value", old.Value)
			}
			if update.Error != nil || update.RowsAffected != 1 {
				return errRelaySave
			}

			if e := tx.Where("inbound_id = ? AND email = ?", in.Id, client.Email).Delete(&xray.ClientTraffic{}).Error; e != nil {
				return e
			}
			unlink := tx.Where("inbound_id = ? AND client_id = ?", in.Id, createdClient.Id).Delete(&model.ClientInbound{})
			if unlink.Error != nil || unlink.RowsAffected != 1 {
				return errRelaySave
			}
			remove := tx.Where("snapshot_revision = ? AND NOT EXISTS (SELECT 1 FROM client_inbounds WHERE client_id = ? OR inbound_id = ?)", createdClient.SnapshotRevision, createdClient.Id, in.Id).Delete(&createdClient)
			if remove.Error != nil || remove.RowsAffected != 1 {
				return errRelaySave
			}
			var binding model.StudioBinding
			if e := tx.First(&binding, "inbound = ? AND email = ?", in.Id, client.Email).Error; e != nil {
				return e
			}
			// Explicit selections cannot include a pending relay, but
			// automatic grants have reserved its ports since creation.
			if e := dropNodeAccess(tx, userID, binding.Node, nil); e != nil {
				return e
			}
			rolledBackNode = binding.Node
			p, e := getProfile(tx, userID)
			if e != nil {
				return e
			}
			if _, ok := p.Lines[binding.Node]; ok {
				delete(p.Lines, binding.Node)
				if e = saveProfile(tx, userID, p); e != nil {
					return e
				}
			}
			if e := tx.Delete(&binding).Error; e != nil {
				return e
			}
			// The revision trigger covers all configuration edits, including
			// renames, but ignores traffic counters written during reload.
			del := tx.Where("id = ? AND tag = ? AND snapshot_revision = ?", in.Id, in.Tag, in.SnapshotRevision).Delete(&model.Inbound{})
			if del.Error != nil || del.RowsAffected != 1 {
				return errRelaySave
			}
			return nil
		})
		invalidate()
		if err != nil {
			return nil, errors.New("应用失败且配置已变化，请检查入站和路由")
		}
		if apply() != nil {
			return nil, errors.New("已回滚数据库，请检查 Xray 运行状态")
		}
		return nil, errors.New("Xray 应用失败，已回滚")
	}
	return result, nil
}
