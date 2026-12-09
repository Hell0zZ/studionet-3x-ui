package service

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	randv2 "math/rand/v2"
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

var exitCountry = regexp.MustCompile("^(US|ID|GB|VN|TH|MY|PH|ES|MX|DE|FR|IT|BR|JP|SG|AT|BE|NL|PL|PT)$")

type RelayRequest struct {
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
	UUID      string `json:"uuid,omitempty"`
	PublicKey string `json:"publicKey,omitempty"`
	ShortID   string `json:"shortId,omitempty"`
	SNI       string `json:"sni,omitempty"`
	Port      int    `json:"port"`
	Username  string `json:"username"`
	Password  string `json:"password"`
	Running   bool   `json:"running"`
}

var relayMutex sync.Mutex
var relaySNIs = [...]string{
	"www.intel.com",
	"www.adobe.com",
	"www.apple.com",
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
var errRelaySave = errors.New("中转创建失败，请检查配置和可用端口")

func (r RelayRequest) valid() bool {
	if !relayLabel.MatchString(r.Label) || (r.Inbound != "" && r.Inbound != "vless") {
		return false
	}
	if r.Protocol == "direct" {
		return r.Country == "" && r.Host == "" && r.Username == "" && r.Password == "" && r.Port == 0
	}
	return exitCountry.MatchString(r.Country) && (r.Protocol == "socks" || r.Protocol == "http") &&
		r.Port > 0 && r.Port <= 65535 && len(r.Host) <= 253 && (net.ParseIP(r.Host) != nil || relayHost.MatchString(r.Host)) &&
		len(r.Username) > 0 && len(r.Username) <= 255 && len(r.Password) > 0 && len(r.Password) <= 255 &&
		!strings.ContainsFunc(r.Username+r.Password, unicode.IsControl) && !strings.Contains(r.Username, ":")
}

func (r RelayRequest) template(raw, tag string) (string, error) {
	var cfg map[string]any
	dec := json.NewDecoder(strings.NewReader(UnwrapXrayTemplateConfig(raw)))
	dec.UseNumber()
	if dec.Decode(&cfg) != nil {
		return "", errRelaySave
	}
	out, ok := cfg["outbounds"].([]any)
	if !ok || len(out) == 0 {
		return "", errRelaySave
	}

	direct := false
	for _, item := range out {
		ob, _ := item.(map[string]any)

		if ob["tag"] == "direct" && ob["protocol"] == "freedom" {
			direct = true
		}
		if ob["tag"] == tag {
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
		server := map[string]any{"address": r.Host, "port": r.Port, "users": []any{map[string]string{"user": r.Username, "pass": r.Password}}}
		// Validate the new outbound independently of geodata used by existing rules.
		outbound, err := json.Marshal(map[string]any{"tag": tag, "protocol": r.Protocol, "settings": map[string]any{"servers": []any{server}}})
		if err != nil || xray.ValidateOutboundConfig(outbound) != nil {
			return "", errRelaySave
		}
		cfg["outbounds"] = append(out, json.RawMessage(outbound))
	}
	// Keep explicit inbound rules and leading block rules ahead of the relay.
	// A general direct/proxy rule must not capture the new inbound.
	pos := len(rules)
	for i, item := range rules {
		rule, _ := item.(map[string]any)
		if slices.Contains(readInboundTags(rule["inboundTag"]), "in-"+tag) {
			return "", errRelayDuplicate
		}
		if len(readInboundTags(rule["inboundTag"])) == 0 && rule["outboundTag"] != "blocked" {
			if pos == len(rules) {
				pos = i
			}
		}
	}
	routing["rules"] = slices.Insert(rules, pos, any(map[string]any{"type": "field", "inboundTag": []string{"in-" + tag}, "outboundTag": destination}))
	b, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	return string(b), nil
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
	in := model.Inbound{UserId: userID, Remark: r.Label, Tag: "in-" + tag, Enable: true, Sniffing: `{"enabled":false}`}
	realityKey, e := ecdh.X25519().GenerateKey(rand.Reader)
	if e != nil {
		return nil, errRelaySave
	}
	var sid [8]byte
	rand.Read(sid[:])
	result.ShortID = hex.EncodeToString(sid[:])
	result.PublicKey = base64.RawURLEncoding.EncodeToString(realityKey.PublicKey().Bytes())
	result.UUID = uuid.NewString()
	result.SNI = relaySNIs[randv2.IntN(len(relaySNIs))]
	client := model.Client{ID: result.UUID, Flow: "xtls-rprx-vision", Email: "relay-" + rand.Text()[:12], Enable: true, SubID: rand.Text()}
	settings, _ := json.Marshal(map[string]any{"clients": []model.Client{client}, "decryption": "none", "encryption": "none"})
	reality := map[string]any{"target": result.SNI + ":443", "serverNames": []string{result.SNI}, "privateKey": base64.RawURLEncoding.EncodeToString(realityKey.Bytes()), "shortIds": []string{result.ShortID}, "settings": map[string]string{"publicKey": result.PublicKey, "fingerprint": "chrome", "serverName": result.SNI, "spiderX": "/"}}
	stream, _ := json.Marshal(map[string]any{"network": "tcp", "security": "reality", "realitySettings": reality})
	in.Protocol = model.VLESS
	in.Settings = string(settings)
	in.StreamSettings = string(stream)
	db := database.GetDB().Session(&gorm.Session{Logger: logger.Discard})
	var old model.Setting
	var next string
	var missing bool
	invalidate := func() { InvalidateSettingKey(key); InvalidateSubData(); InvalidateAllInboundMeta() }
	transaction := func(fn func(*gorm.DB) error) error {
		studioLock.Lock()
		defer studioLock.Unlock()
		return db.Transaction(fn)
	}
	err := transaction(func(tx *gorm.DB) error {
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

			if e = new(InboundService).AddClientStat(tx, in.Id, &client); e != nil {
				return e
			}
			if e = new(ClientService).SyncInbound(tx, in.Id, []model.Client{client}); e != nil {
				return e
			}
			if e = bindStudio(tx, in, client.Email, next, r.Country); e != nil {
				return e
			}
			return saveSettingOn(tx, key, next)
		}
		return errRelaySave
	})
	if err != nil {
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
			if e := tx.Where("inbound_id = ?", in.Id).Delete(&model.ClientInbound{}).Error; e != nil {
				return e
			}
			if e := tx.Where("email = ? AND uuid = ?", client.Email, client.ID).Delete(&model.ClientRecord{}).Error; e != nil {
				return e
			}
			var binding model.StudioBinding
			if e := tx.First(&binding, "inbound = ? AND email = ?", in.Id, client.Email).Error; e != nil {
				return e
			}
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
			del := tx.Where("id = ? AND tag = ? AND settings = ?", in.Id, in.Tag, in.Settings).Delete(&model.Inbound{})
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
