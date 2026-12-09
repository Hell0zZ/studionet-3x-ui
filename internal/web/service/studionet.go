package service

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
	"net"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

type Policy struct {
	Provider string `json:"provider"`
	Strict   bool   `json:"strict"`
}
type Observation struct {
	Country                                                                string `json:"observed_country"`
	IP, Resolver, ResolverCountry, Evidence, Failure, Checked, Fingerprint string
	Millis                                                                 int
}
type StudioLine struct {
	ID, Country string
	Override    *Policy
	Observation
}

// Only the owner can request a link. Legacy digest-only grants remain valid.
func (p profile) linkToken(g model.StudioGrant) string {
	if p.LinkKey == "" || p.Nonces[g.ID] == "" {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(p.LinkKey))
	mac.Write([]byte(g.ID + ":" + p.Nonces[g.ID]))
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(mac.Sum(nil))
}

func (p *profile) newLink(g *model.StudioGrant) string {
	if p.LinkKey == "" {
		p.LinkKey = rand.Text() + rand.Text()
	}
	if p.Nonces == nil {
		p.Nonces = map[string]string{}
	}
	p.Nonces[g.ID] = rand.Text()
	token := p.linkToken(*g)
	g.Digest = digest(token)
	return token
}

type profile struct {
	LinkKey  string
	Nonces   map[string]string
	Entry    string
	Policies map[string]Policy
	Lines    map[string]*StudioLine
}
type StudioRequest struct {
	Action, ID, Name, Scope, Filter, Entry, Country, Provider string
	Strict                                                    bool
}
type studioRow struct {
	ID         string         `json:"node_id"`
	Name       string         `json:"name"`
	Kind       string         `json:"type"`
	Country    string         `json:"country"`
	IP         string         `json:"exit_ip"`
	Checked    string         `json:"checked_at"`
	Enabled    bool           `json:"enabled"`
	Health     string         `json:"health"`
	DNS        Policy         `json:"dns"`
	Connection map[string]any `json:"connection,omitempty"`
}
type studioItem struct {
	studioRow
	InboundID                                    int
	Failure, Resolver, ResolverCountry, Evidence string
	Millis                                       int
	Override                                     bool
	Checking                                     bool
	key, fp                                      string
	credentials                                  RelayResult
}
type studioView struct {
	Server, Entry, Token, ServerName string
	Running                          bool
	Policies                         map[string]Policy
	Nodes                            []studioItem
	Grants                           []model.StudioGrant
}

var studioLock sync.Mutex
var ErrStudioAuth = errors.New("unauthorized")
var errStudio = errors.New("请检查公网入口、授权范围或线路参数")
var countryPattern = regexp.MustCompile("^[A-Z]{2}$")

func digest(x string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(x))) }
func studioDB() *gorm.DB     { return database.GetDB().Session(&gorm.Session{Logger: logger.Discard}) }
func getProfile(db *gorm.DB, owner int) (profile, error) {
	p := profile{Policies: map[string]Policy{"MY": {"quad9", true}}, Lines: map[string]*StudioLine{}}
	var r model.StudioProfile
	err := db.First(&r, "owner = ?", owner).Error
	if database.IsNotFound(err) {
		return p, nil
	}
	if err != nil || json.Unmarshal([]byte(r.Data), &p) != nil || p.Lines == nil || p.Policies == nil {
		return p, errStudio
	}
	return p, nil
}
func saveProfile(db *gorm.DB, owner int, p profile) error {
	b, e := json.Marshal(p)
	if e != nil {
		return e
	}
	return db.Save(&model.StudioProfile{Owner: owner, Data: string(b)}).Error
}
func (p profile) policy(l *StudioLine) Policy {
	if l.Country == "" && l.Override != nil {
		return *l.Override
	}
	if v, ok := p.Policies[l.Country]; ok {
		return v
	}
	return Policy{"quad9", true}
}
func inScope(g model.StudioGrant, n studioRow) bool {
	if g.Scope == "server" || g.Scope == "all_nodes" {
		return true
	}
	if g.Scope == "selected" {
		return slices.Contains(strings.Split(g.Filter, ","), n.ID)
	}
	return n.Kind == "residential" && (g.Scope == "all" || g.Scope == "country" && g.Filter == n.Country)
}
func (p profile) inventory(db *gorm.DB, owner int, running bool, now time.Time) ([]studioItem, error) {
	var rows []model.Inbound
	if e := db.Where("user_id = ? AND node_id IS NULL AND (tag LIKE ? OR tag IN ?)", owner, "in-relay-%", []string{"in-server-direct", "in-hk-direct"}).Order("id").Find(&rows).Error; e != nil {
		return nil, e
	}
	items := []studioItem{}
	if len(rows) == 0 {
		return items, nil
	}
	var bindings []model.StudioBinding
	if err := db.Find(&bindings).Error; err != nil {
		return nil, err
	}
	owned := map[int]model.StudioBinding{}
	for _, b := range bindings {
		owned[b.Inbound] = b
	}
	var setting model.Setting
	if e := db.Where("key = ?", "xrayTemplateConfig").First(&setting).Error; e != nil {
		return nil, e
	}
	var cfg struct {
		Outbounds []json.RawMessage
		Routing   struct {
			Rules []struct {
				InboundTag  []string
				OutboundTag string
				Disabled    bool
			}
		}
	}
	if json.Unmarshal([]byte(UnwrapXrayTemplateConfig(setting.Value)), &cfg) != nil {
		return nil, errStudio
	}
	outs := map[string]string{}
	for _, raw := range cfg.Outbounds {
		var ob struct{ Tag, Protocol string }
		if json.Unmarshal(raw, &ob) != nil {
			return nil, errStudio
		}
		if ob.Protocol == "socks" || ob.Protocol == "http" || ob.Protocol == "freedom" && ob.Tag == "direct" {
			outs[ob.Tag] = string(raw)
		}
	}
	routes := map[string]string{}
	for _, r := range cfg.Routing.Rules {
		if !r.Disabled {
			for _, t := range r.InboundTag {
				if _, ok := routes[t]; !ok {
					routes[t] = r.OutboundTag
				}
			}
		}
	}
	var active map[string]int
	liveOut := map[string]string{}
	if proc := currentXrayProcess(); running && proc != nil {
		active = map[string]int{}
		if cfg := proc.GetConfig(); cfg != nil {
			var objects []json.RawMessage
			if json.Unmarshal(cfg.OutboundConfigs, &objects) != nil {
				return nil, errStudio
			}
			for _, raw := range objects {
				var ob struct{ Tag string }
				if json.Unmarshal(raw, &ob) != nil {
					return nil, errStudio
				}
				liveOut[ob.Tag] = resourceHash(raw)
			}
			for _, i := range cfg.InboundConfigs {
				active[i.Tag] = i.Port
			}
		}
	}
	for _, in := range rows {
		var clients struct{ Clients []model.Client }
		if json.Unmarshal([]byte(in.Settings), &clients) != nil || len(clients.Clients) != 1 || in.Protocol != model.VLESS {
			continue
		}
		c := clients.Clients[0]
		b, ok := owned[in.Id]
		if !ok || b.Tag != in.Tag || b.Email != c.Email {
			continue
		}
		key := b.Node
		l := p.Lines[key]
		if l == nil {
			l = &StudioLine{ID: key}
			p.Lines[key] = l
		}
		country := l.Country
		kind, target := "residential", strings.TrimPrefix(in.Tag, "in-")
		if !strings.HasPrefix(in.Tag, "in-relay-") {
			kind = "server_direct"
			target = "direct"
		}
		creds, e := studioCredentials(in)
		n := studioItem{studioRow: studioRow{l.ID, in.Remark, kind, country, l.IP, l.Checked, in.Enable && c.Enable, "ready", p.policy(l), nil}, InboundID: in.Id, Failure: l.Failure, Resolver: l.Resolver, ResolverCountry: l.ResolverCountry, Evidence: l.Evidence, Millis: l.Millis, Override: l.Override != nil, key: key, credentials: creds}
		n.fp = digest(fmt.Sprint(in.Port, in.StreamSettings, c.ID, outs[target], n.Country, n.DNS))
		_, n.Checking = manualProbes.Load(n.ID)
		if l.Fingerprint != n.fp {
			n.Checked = ""
			n.IP = ""
			n.Failure = ""
			n.Resolver = ""
			n.ResolverCountry = ""
			n.Evidence = ""
			n.Millis = 0
		}
		switch {
		case !n.Enabled:
			n.Health = "disabled"
		case e != nil || routes[in.Tag] != target || outs[target] == "":
			n.Health = "failed"
			n.Failure = "入站或路由异常"
			n.credentials = RelayResult{}
		case !running || active != nil && (active[in.Tag] != in.Port || liveOut[target] != resourceHash(json.RawMessage(outs[target]))):
			n.Health = "offline"
		}
		items = append(items, n)
	}
	return items, nil
}
func studioRead(db *gorm.DB, owner int, running bool, now time.Time) (studioView, profile, error) {
	var inst model.StudioInstance
	var v studioView
	p, e := getProfile(db, owner)
	if e != nil {
		return v, p, e
	}
	if e = db.First(&inst, 1).Error; database.IsNotFound(e) {
		inst = model.StudioInstance{ID: 1, Server: uuid.NewString()}
		e = db.Create(&inst).Error
	}
	if e != nil {
		return v, p, e
	}
	v.Server = inst.Server
	v.Entry = p.Entry
	v.Policies = p.Policies
	v.Running = running
	count := len(p.Lines)
	v.Nodes, e = p.inventory(db, owner, running, now)
	if e == nil && len(p.Lines) != count {
		e = saveProfile(db, owner, p)
	}
	if e == nil {
		e = db.Where("owner = ?", owner).Order("name").Find(&v.Grants).Error
		for i, g := range v.Grants {
			if g.ID == v.Server && g.Scope == "server" {
				v.ServerName = g.Name
			}
			t := p.linkToken(g)
			v.Grants[i].CanCopy = t != "" && digest(t) == g.Digest
		}
	}
	return v, p, e
}
func StudioAdmin(owner int, r StudioRequest) (studioView, error) {
	studioLock.Lock()
	defer studioLock.Unlock()
	var v studioView
	if owner <= 0 {
		return v, errStudio
	}
	running := new(XrayService).IsXrayRunning()
	err := studioDB().Transaction(func(db *gorm.DB) error {
		var p profile
		var e error
		v, p, e = studioRead(db, owner, running, time.Now())
		if e != nil || r.Action == "" {
			return e
		}
		var g model.StudioGrant
		var token string
		policy := Policy{r.Provider, r.Strict}
		if r.Provider != "" && providers[r.Provider] == "" {
			return errStudio
		}
		switch r.Action {
		case "server", "saveServer":
			var admin model.User
			if db.Select("id").First(&admin).Error != nil || admin.Id != owner {
				return errStudio
			}
			g = model.StudioGrant{ID: v.Server, Owner: owner, Scope: "server", Enabled: true}
			for _, existing := range v.Grants {
				if existing.ID == v.Server {
					g = existing
				}
			}
			if r.Action == "server" {
				if v.ServerName != "" {
					v.Token = p.linkToken(g)
					if v.Token == "" || digest(v.Token) != g.Digest {
						return errStudio
					}
				}
				return nil
			}
			r.Name = strings.TrimSpace(r.Name)
			if !regexp.MustCompile(`^[\pL\pN_. -]{1,64}$`).MatchString(r.Name) || len(r.Entry) > 253 || net.ParseIP(r.Entry) == nil && !relayHost.MatchString(r.Entry) {
				return errStudio
			}
			p.Entry = r.Entry
			g.Name = r.Name
			if g.Digest == "" {
				p.newLink(&g)
			}
			token = p.linkToken(g)
			if token == "" || digest(token) != g.Digest {
				return errStudio
			}
			if e = db.Save(&g).Error; e != nil {
				return e
			}
		case "entry":
			if len(r.Entry) > 253 || net.ParseIP(r.Entry) == nil && !relayHost.MatchString(r.Entry) {
				return errStudio
			}
			p.Entry = r.Entry
		case "policy":
			if !exitCountry.MatchString(r.Country) || r.Provider == "" {
				return errStudio
			}
			p.Policies[r.Country] = policy
		case "check", "all":
			for i := range v.Nodes {
				n := &v.Nodes[i]
				if n.Health == "ready" && (r.Action == "all" || r.ID == n.ID) {
					n.Checking = true
				}
			}
			return nil
		case "line", "delete":
			found := false
			for _, n := range v.Nodes {
				if n.ID != r.ID {
					continue
				}
				found = true
				l := p.Lines[n.key]
				if r.Action == "delete" {
					if n.Enabled || removeStudio(db, owner, n) != nil {
						return errStudio
					}
					delete(p.Lines, n.key)
				}
				if r.Action == "line" {
					if r.Name != "" && r.Name != n.Name {
						if !relayLabel.MatchString(r.Name) {
							return errStudio
						}
						var count int64
						if db.Model(&model.Inbound{}).Where("user_id = ? AND remark = ?", owner, r.Name).Count(&count).Error != nil || count != 0 {
							return errStudio
						}
						q := db.Model(&model.Inbound{}).Where("id = ? AND user_id = ? AND remark = ?", n.InboundID, owner, n.Name).Update("remark", r.Name)
						if q.Error != nil || q.RowsAffected != 1 {
							return errStudio
						}
					}
					if (n.Kind == "residential" && !exitCountry.MatchString(r.Country)) || (n.Kind == "server_direct" && r.Country != "") {
						return errStudio
					}
					l.Country = r.Country

					l.Override = nil
					if n.Kind == "server_direct" && r.Provider != "" {
						l.Override = &policy
					}
				}

			}
			if !found {
				return errStudio
			}
		case "link", "create", "rotate", "toggle", "revoke", "rename":
			if r.Action == "create" {
				if p.Entry == "" || !relayLabel.MatchString(r.Name) {
					return errStudio
				}
				switch r.Scope {
				case "all", "all_nodes":
					r.Filter = ""
				case "country":
					if !countryPattern.MatchString(r.Filter) {
						return errStudio
					}
				case "selected":
					for _, id := range strings.Split(r.Filter, ",") {
						if !slices.ContainsFunc(v.Nodes, func(n studioItem) bool { return n.ID == id }) {
							return errStudio
						}
					}
				default:
					return errStudio
				}
				g = model.StudioGrant{ID: uuid.NewString(), Owner: owner, Name: r.Name, Scope: r.Scope, Filter: r.Filter, Enabled: true}
			} else if db.Where("owner = ? AND id = ?", owner, r.ID).First(&g).Error != nil {
				return errStudio
			}
			if g.Scope == "server" && r.Action != "rotate" && r.Action != "link" {
				return errStudio
			}
			switch r.Action {
			case "link":
				v.Token = p.linkToken(g)
				if v.Token == "" || digest(v.Token) != g.Digest {
					return errStudio
				}
				return nil
			case "revoke":
				delete(p.Nonces, g.ID)
				e = db.Delete(&g).Error
			case "toggle":
				g.Enabled = !g.Enabled
			case "rename":
				if !relayLabel.MatchString(r.Name) {
					return errStudio
				}
				g.Name = r.Name
			default:
				token = p.newLink(&g)
			}
			if r.Action != "revoke" {
				e = db.Save(&g).Error
			}
			if e != nil {
				return e
			}
		default:
			return errStudio
		}
		if e = saveProfile(db, owner, p); e != nil {
			return e
		}
		v, _, e = studioRead(db, owner, running, time.Now())
		v.Token = token
		return e
	})
	if err != nil {
		return studioView{}, errStudio
	}
	if r.Action == "check" || r.Action == "all" {
		found := false
		for _, n := range v.Nodes {
			if n.Checking && n.Health == "ready" && (r.Action == "all" || n.ID == r.ID) {
				manualProbes.LoadOrStore(n.ID, struct{}{})
				found = true
			}
		}
		if !found {
			return studioView{}, errors.New("没有可检测的运行中线路")
		}
	}
	if r.Action == "delete" && running {
		new(XrayService).SetToNeedRestart()
	}
	if r.Action == "delete" || r.Action == "line" {
		InvalidateSettingKey("xrayTemplateConfig")
		InvalidateSubData()
		InvalidateAllInboundMeta()
	}
	return v, nil
}
func StudioSnapshot(token string, running bool) (any, error) {
	if len(token) != 52 {
		return nil, ErrStudioAuth
	}
	studioLock.Lock()
	defer studioLock.Unlock()
	var result any
	e := studioDB().Transaction(func(db *gorm.DB) error {
		var g model.StudioGrant
		err := db.Clauses(clause.Locking{Strength: "SHARE"}).Where("digest = ? AND enabled = ?", digest(token), true).First(&g).Error
		if database.IsNotFound(err) {
			return ErrStudioAuth
		}
		if err != nil {
			return err
		}
		now := time.Now().UTC().Truncate(time.Second)
		v, _, err := studioRead(db, g.Owner, running, now)
		if err != nil || v.Entry == "" {
			return errStudio
		}
		if g.Scope == "server" {
			var others []int
			if e := db.Model(&model.Inbound{}).Distinct("user_id").Where("user_id <> ? AND node_id IS NULL AND (tag LIKE ? OR tag IN ?)", g.Owner, "in-relay-%", []string{"in-hk-direct", "in-server-direct"}).Order("user_id").Pluck("user_id", &others).Error; e != nil {
				return e
			}
			for _, id := range others {
				other, _, e := studioRead(db, id, running, now)
				if e != nil {
					return e
				}
				v.Nodes = append(v.Nodes, other.Nodes...)
			}
		}
		nodes := []studioRow{}
		for _, n := range v.Nodes {
			if !inScope(g, n.studioRow) {
				continue
			}
			if n.Health == "ready" {
				c := n.credentials
				n.Connection = map[string]any{"server": v.Entry, "port": c.Port, "uuid": c.UUID, "sni": c.SNI, "public_key": c.PublicKey, "short_id": c.ShortID, "protocol": "vless", "transport": "tcp", "security": "reality", "flow": "xtls-rprx-vision", "fingerprint": "chrome", "udp": false}
			}
			nodes = append(nodes, n.studioRow)
		}
		if v.ServerName == "" {
			v.ServerName = v.Entry
		}
		b, _ := json.Marshal([]any{v.ServerName, nodes})
		result = map[string]any{"schema_version": 1, "server_id": v.Server, "server_name": v.ServerName, "generated_at": now, "expires_at": now.Add(30 * time.Minute), "complete": true, "revision": digest(string(b)), "nodes": nodes}
		return nil
	})
	return result, e
}
