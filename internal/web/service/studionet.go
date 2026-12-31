package service

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/ipquality"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

type Policy struct {
	Provider string `json:"provider"`
	Strict   bool   `json:"strict"`
}
type Observation struct {
	exitStartedAt                                                          int64  // Local probe timing, persisted separately from DNS results.
	exitChangedAt                                                          int64  // A retry may return to the original exit.
	exitOnly                                                               bool   // Latency observed a new address without verifying DNS.
	Country                                                                string `json:"observed_country"`
	IP, Resolver, ResolverCountry, Evidence, Failure, Checked, Fingerprint string
	Millis                                                                 int
}
type StudioLine struct {
	RelayProvider  string `json:",omitempty"`
	IPTypeOverride string `json:",omitempty"`
	ID, Country    string
	PausedAt       string
	LastExit       string
	LastExitHash   string            `json:",omitempty"`
	RoyalStartedAt int64             `json:",omitempty"`
	Quality        *ipquality.Report `json:",omitempty"`
	QualityProbeAt int64             `json:",omitempty"`
	Override       *Policy
	Generation     uint64
	Observation
}

func (l *StudioLine) invalidateProbe() {
	l.Generation++
	l.Observation = Observation{}
}

func (l *StudioLine) probeFingerprint(in *model.Inbound, c *model.Client, method string, outbound json.RawMessage, dns Policy) string {
	fp := fmt.Sprint(in.Port, in.StreamSettings, c.ID, string(outbound), l.Country, dns)
	if in.Protocol == model.Shadowsocks {
		fp += fmt.Sprint(in.Protocol, method, c.Password)
	}
	// Preserve checks from before generation tracking until a relevant setting changes.
	if l.Generation != 0 {
		fp += fmt.Sprintf("#%d", l.Generation)
	}
	return digest(fp)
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
	QualityDisabled bool `json:",omitempty"`
	LinkKey         string
	Nonces          map[string]string
	Entry           string
	Policies        map[string]Policy
	Lines           map[string]*StudioLine
}
type StudioRequest struct {
	Action, ID, Name, Scope, Filter, Entry, Country, Provider string
	IPType                                                    string
	Strict, ClearOverride, DisableFirst                       bool
}
type studioRow struct {
	Protocol    string         `json:"protocol,omitempty"` // Empty means the original v1 VLESS format.
	BlockReason string         `json:"block_reason,omitempty"`
	PausedAt    string         `json:"paused_at,omitempty"`
	ID          string         `json:"node_id"`
	Name        string         `json:"name"`
	Kind        string         `json:"type"`
	Country     string         `json:"country"`
	Observed    string         `json:"resolver_country,omitempty"`
	IP          string         `json:"exit_ip"`
	Checked     string         `json:"checked_at"`
	Enabled     bool           `json:"enabled"`
	Health      string         `json:"health"`
	DNS         Policy         `json:"dns"`
	Connection  map[string]any `json:"connection,omitempty"`

	Dynamic *StudioDynamicStatus `json:"dynamic_ip,omitempty"`
}
type studioItem struct {
	studioRow
	remoteDNS                                    bool
	Quality                                      *ipquality.Report `json:"quality,omitempty"`
	RoyalSession                                 string            `json:"royal_session,omitempty"`
	RoyalMinutes                                 int               `json:"royal_minutes,omitempty"`
	RoyalExpiresAt                               int64             `json:"royal_expires_at,omitempty"`
	InboundID                                    int
	Failure, Resolver, ResolverCountry, Evidence string
	Millis                                       int
	Override                                     bool
	Checking                                     bool
	key, fp, remark                              string
	generation                                   uint64
	credentials                                  RelayResult
	royalHash                                    string
	inbound                                      model.Protocol
}

// Keep dns.provider for v1 routers, which still send pre-resolved IPs.
// It is not the upstream SOCKS resolver and must not drive a SOCKS5H probe.
func (n studioItem) probePolicy() Policy {
	if n.remoteDNS {
		return Policy{}
	}
	return n.DNS
}

type studioView struct {
	QualitySource        *ipquality.Source `json:"quality_source,omitempty"`
	QualityEnabled       bool              `json:"quality_enabled"`
	ServerTime           int64             `json:"server_time"`
	Server, Entry, Token string
	Running              bool
	Policies             map[string]Policy
	Nodes                []studioItem
	PreviewNodes         []studioRow
	Grants               []model.StudioGrant
}

var studioLock sync.Mutex
var ErrStudioAuth = errors.New("unauthorized")
var errStudio = errors.New("请检查公网入口、授权范围或线路参数")
var countryPattern = regexp.MustCompile("^[A-Z]{2}$")
var subscriptionName = regexp.MustCompile(`^[\pL\pN_. -]{1,64}$`)

func digest(x string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(x))) }
func studioDB() *gorm.DB     { return database.GetDB().Session(&gorm.Session{Logger: logger.Discard}) }
func getProfile(db *gorm.DB, owner int) (profile, error) {
	p := profile{Policies: map[string]Policy{}, Lines: map[string]*StudioLine{}}
	for _, country := range relayCountries {
		p.Policies[country] = Policy{"quad9", true}
	}
	var r model.StudioProfile
	err := db.First(&r, "owner = ?", owner).Error
	if database.IsNotFound(err) {
		return p, nil
	}
	if err != nil || json.Unmarshal([]byte(r.Data), &p) != nil || p.Lines == nil || p.Policies == nil {
		return p, errStudio
	}
	for _, l := range p.Lines {
		if l != nil && l.PausedAt == "" && l.ResolverCountry == "CN" && net.ParseIP(l.Resolver) != nil {
			l.PausedAt = l.Checked
			if l.PausedAt == "" {
				l.PausedAt = time.Now().UTC().Format(time.RFC3339)
			}
		}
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

// Only an explicit all_nodes request authorizes future nodes. A list of every
// current node is still a fixed selection, including on older clients.
func assignStudioScope(g *model.StudioGrant, r StudioRequest, nodes []studioItem) error {
	scope := r.Scope
	if scope == "" && r.Action == "assign" {
		scope = "selected" // Existing editors only sent Filter when editing.
	}
	switch scope {
	case "all_nodes":
		if r.Filter != "" {
			return errStudio
		}
	case "selected":
		if r.Filter == "" {
			return errStudio
		}
		valid := map[string]bool{}
		for _, n := range nodes {
			valid[n.ID] = !relayApplying(n.InboundID)
		}
		for _, id := range strings.Split(r.Filter, ",") {
			if !valid[id] {
				return errStudio
			}
			delete(valid, id)
		}
	default:
		return errStudio
	}
	g.Scope, g.Filter = scope, r.Filter
	return nil
}

// Xray rebuilds its client list from the normalized memberships, excluding depleted users.
// Read only the identity fields needed to check the managed clients in a single query.
type studioClientID struct {
	InboundID         int
	Email, UUID, Flow string
}

func studioClients(db *gorm.DB, ids []int) (map[studioClientID]bool, error) {
	var rows []studioClientID
	err := db.Table("client_inbounds AS ci").
		Select("ci.inbound_id, c.email, c.uuid, ci.flow_override AS flow").
		Joins("JOIN clients AS c ON c.id = ci.client_id").
		Joins("LEFT JOIN client_traffics AS t ON t.inbound_id = ci.inbound_id AND t.email = c.email").
		Where("ci.inbound_id IN ? AND c.enable = ? AND (t.id IS NULL OR t.enable = ?)", ids, true, true).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	clients := make(map[studioClientID]bool, len(rows))
	for _, c := range rows {
		clients[c] = true
	}
	return clients, nil
}

func studioApplied(live xray.InboundConfig, in model.Inbound, c model.Client) bool {
	if live.Port != in.Port || live.Protocol != string(in.Protocol) {
		return false
	}
	var clients struct {
		Clients                   []model.Client
		Method, Network, Password string
	}
	// The generated config omits panel-only fields such as enable and subId.
	if json.Unmarshal(live.Settings, &clients) != nil || len(clients.Clients) != 1 {
		return false
	}
	got := clients.Clients[0]
	if in.Protocol == model.Shadowsocks {
		return got.Email == c.Email && c.Password != "" && got.Password == c.Password && clients.Method == relaySSMethod && clients.Network == "tcp" && clients.Password == ""
	}
	if got.Email != c.Email || got.ID != c.ID || got.Flow != c.Flow {
		return false
	}
	type stream struct {
		Network, Security string
		RealitySettings   map[string]any
	}
	var desired, actual stream
	if json.Unmarshal([]byte(in.StreamSettings), &desired) != nil || json.Unmarshal(live.StreamSettings, &actual) != nil {
		return false
	}
	// XrayService strips the UI's derived public key and client preferences before loading.
	delete(desired.RealitySettings, "settings")
	delete(actual.RealitySettings, "settings")
	return reflect.DeepEqual(desired, actual)
}

// A managed row keeps its ID even if a legacy generic edit changed its tag.
func managedStudioInbounds(db *gorm.DB) *gorm.DB {
	return db.Model(&model.Inbound{}).Where("node_id IS NULL AND id IN (?)", db.Model(&model.StudioBinding{}).Select("inbound"))
}

func (p profile) inventory(db *gorm.DB, owner int, running bool, _ time.Time) ([]studioItem, error) {
	var rows []model.Inbound
	if e := managedStudioInbounds(db).Where("user_id = ?", owner).Order("id").Find(&rows).Error; e != nil {
		return nil, e
	}
	return p.studioItems(db, rows, running)
}

func (p profile) studioItems(db *gorm.DB, rows []model.Inbound, running bool) ([]studioItem, error) {
	items := make([]studioItem, 0, len(rows))
	if len(rows) == 0 {
		return items, nil
	}
	ids := make([]int, 0, len(rows))
	for _, in := range rows {
		ids = append(ids, in.Id)
	}
	var bindings []model.StudioBinding
	if err := db.Where("inbound IN ?", ids).Find(&bindings).Error; err != nil {
		return nil, err
	}
	owned := map[int]model.StudioBinding{}
	for _, b := range bindings {
		owned[b.Inbound] = b
	}
	eligible, err := studioClients(db, ids)
	if err != nil {
		return nil, err
	}
	var setting model.Setting
	if e := db.Where("key = ?", "xrayTemplateConfig").First(&setting).Error; e != nil {
		return nil, e
	}
	var cfg xray.Config
	if json.Unmarshal([]byte(UnwrapXrayTemplateConfig(setting.Value)), &cfg) != nil {
		return nil, errStudio
	}
	routes, err := parseStudioRoutes(&cfg)
	if err != nil {
		return nil, err
	}
	var active map[string]xray.InboundConfig
	var liveRoutes *studioRoutes
	if proc := currentXrayProcess(); running && proc != nil {
		active = map[string]xray.InboundConfig{}
		if live := proc.GetConfig(); live != nil {
			liveRoutes, _ = parseStudioRoutes(live)
			for _, i := range live.InboundConfigs {
				active[i.Tag] = i
			}
		}
	}
	for _, in := range rows {
		b, ok := owned[in.Id]
		if !ok {
			continue
		}
		key := b.Node
		l := p.Lines[key]
		if l == nil {
			l = &StudioLine{ID: key}
			p.Lines[key] = l
		}
		var clients struct{ Clients []model.Client }
		var c model.Client
		validClient := json.Unmarshal([]byte(in.Settings), &clients) == nil && len(clients.Clients) == 1
		if validClient {
			c = clients.Clients[0]
		}
		kind, target := "residential", studioTarget(b)
		if target == "direct" {
			kind = "server_direct"
		}
		creds, e := studioCredentials(in)
		n := studioItem{
			studioRow: studioRow{ID: key, Name: studioLabel(in), Kind: kind, Country: l.Country, Enabled: in.Enable && (!validClient || c.Enable), Health: "ready", DNS: p.policy(l)},
			inbound:   in.Protocol, InboundID: in.Id, Override: l.Override != nil, key: key, remark: in.Remark, generation: l.Generation, credentials: creds,
		}
		// A successful IPRoyal lookup is independent of the full DNS check.
		// Never reuse an address from a different upstream/session.
		validBinding := routes.validBinding(b)
		if validBinding && b.OutboundHash != "" {
			// A manual type change does not change the observed exit.
			if l.LastExitHash == b.OutboundHash && net.ParseIP(l.LastExit) != nil {
				n.IP = l.LastExit
			}
			req := routes.relayRequest(target)
			n.remoteDNS = req.Protocol == relaySOCKS5H
			if session := req.providerSession(l); session != "" {
				n.royalHash = b.OutboundHash
				n.RoyalSession = session
				n.RoyalMinutes = req.royalMinutes()
			}
		}
		n.fp = l.probeFingerprint(&in, &c, creds.Method, routes.outbounds[target], n.probePolicy())
		if queued, ok := manualProbes.Load(n.ID); ok {
			n.Checking = queued == n.fp
			if !n.Checking {
				manualProbes.CompareAndDelete(n.ID, queued)
			}
		}
		if l.Fingerprint == n.fp {
			n.Failure, n.Evidence, n.Millis = l.Failure, l.Evidence, l.Millis
			if n.Failure == "递归解析器待核验" {
				n.Failure = dnsRegionUnverified
			}
			if _, err := time.Parse(time.RFC3339, l.Checked); err == nil {
				n.Checked = l.Checked
				if net.ParseIP(l.IP) != nil {
					n.IP = l.IP
				}
				if net.ParseIP(l.Resolver) != nil {
					n.Resolver = l.Resolver
					if countryPattern.MatchString(l.ResolverCountry) {
						n.ResolverCountry = l.ResolverCountry
					}
				}
			}
		}
		if n.RoyalMinutes > 0 && n.IP != "" {
			if start := l.royalStart(n.IP, n.royalHash); start > 0 {
				n.RoyalExpiresAt = start + int64(n.RoyalMinutes)*time.Minute.Milliseconds()
			}
		}
		if q := l.Quality; !p.QualityDisabled && q != nil && n.royalHash != "" && n.royalHash == l.LastExitHash &&
			q.IP == n.IP && q.IP == l.LastExit && q.ExpectedCountry == n.Country {
			report := *q
			report.Until(n.RoyalExpiresAt)
			n.Quality = &report
		}
		invalidPolicy := providers[n.DNS.Provider] == ""
		if invalidPolicy {
			n.DNS = Policy{"quad9", true}
		}
		if n.Country != "" && !countryPattern.MatchString(n.Country) {
			n.Country, invalidPolicy = "", true
		}
		live, present := active[in.Tag]
		switch {
		case !in.Enable && present && (gates[key] == nil || !gates[key].disabled):
			n.Health = "offline"
		case !n.Enabled:
			n.Health = "disabled"
		case invalidPolicy || e != nil || !validClient || (in.Protocol != model.VLESS && in.Protocol != model.Shadowsocks) || b.Tag != in.Tag || b.Email != c.Email || !validBinding:
			n.Health = "failed"
			n.Failure = "入站、DNS 或路由配置异常"
			n.credentials = RelayResult{}
		case !running || relayApplying(in.Id) || !eligible[studioClientID{in.Id, c.Email, c.ID, c.Flow}]:
			n.Health = "offline"
		case active != nil && (!present || !studioApplied(live, in, c) || liveRoutes == nil || !liveRoutes.validBinding(b) || liveRoutes.outboundHash(target) != routes.outboundHash(target)):
			n.Health = "offline"
		}
		if l.PausedAt != "" {
			n.BlockReason = "dns_cn"
			n.PausedAt = l.PausedAt
			if n.Health == "ready" {
				n.Health = "paused"
			}
		}
		if n.inbound == model.Shadowsocks {
			n.Protocol = "ss"
		}
		items = append(items, n)
	}
	return items, nil
}

func studioInventory(db *gorm.DB, owner int, running bool, now time.Time) (studioView, profile, error) {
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
	v.QualityEnabled = !p.QualityDisabled
	v.Entry = p.Entry
	v.Policies = p.Policies
	v.Running = running
	count := len(p.Lines)
	v.Nodes, e = p.inventory(db, owner, running, now)
	if e == nil && len(p.Lines) != count {
		e = saveProfile(db, owner, p)
	}
	return v, p, e
}

// Only the panel needs every grant, its copy status and its assigned ports.
// A feed already has its authenticated grant and reads just its own access rows.
func studioRead(db *gorm.DB, owner int, running bool, now time.Time) (studioView, profile, error) {
	v, p, e := studioInventory(db, owner, running, now)
	if e == nil {
		e = db.Where("owner = ?", owner).Order("name").Find(&v.Grants).Error
		for i, g := range v.Grants {
			t := p.linkToken(g)
			v.Grants[i].CanCopy = t != "" && digest(t) == g.Digest
		}
		if e == nil {
			e = grantPorts(db, v.Grants)
		}
	}
	return v, p, e
}

func (v *studioView) previewLegacyServer(db *gorm.DB) error {
	for _, g := range v.Grants {
		if g.ID == v.Server && g.Scope == "server" {
			var err error
			v.PreviewNodes, err = studioSubscriptionRows(db, *v, g, studioFeedOptions{includeSS: true})
			return err
		}
	}
	return nil
}

// Edit only the display label and line policy. The inbound tag and grant
// memberships are keyed by the original binding, independent of the label.
func (p profile) editStudioLine(db *gorm.DB, owner int, n studioItem, r StudioRequest) error {
	l := p.Lines[n.key]
	if r.IPType != "" {
		override, ok := relayIPTypeOverride(r.IPType)
		if !ok || n.Kind != "residential" {
			return errStudio
		}
		if override == "static" && l.IPTypeOverride != override {
			// Discard the old report and any pending quality lookup,
			// without invalidating the independent DNS observation.
			l.Quality = nil
			if n.RoyalSession != "" {
				l.QualityProbeAt = max(l.QualityProbeAt, time.Now().UnixMilli())
			}
		}
		l.IPTypeOverride = override
	}
	if r.Name != "" && r.Name != n.remark {
		if !relayLabel.MatchString(r.Name) {
			return errStudio
		}
		var count int64
		if db.Model(&model.Inbound{}).Where("user_id = ? AND remark = ?", owner, r.Name).Count(&count).Error != nil {
			return errStudio
		}
		if count != 0 {
			return errRelayDuplicate
		}
		q := db.Model(&model.Inbound{}).Where("id = ? AND user_id = ? AND remark = ?", n.InboundID, owner, n.remark).Update("remark", r.Name)
		if q.Error != nil || q.RowsAffected != 1 {
			return errStudio
		}
	}
	if (n.Kind == "residential" && !exitCountry.MatchString(r.Country)) || (n.Kind == "server_direct" && r.Country != "") {
		return errStudio
	}
	if n.Kind == "residential" || r.ClearOverride {
		l.Override = nil
	} else if r.Provider != "" {
		l.Override = &Policy{r.Provider, r.Strict}
	}
	l.Country = r.Country
	if l.Country != n.Country {
		l.Quality = nil
	}
	if l.Country != n.Country || (!n.remoteDNS && p.policy(l) != n.DNS) {
		l.invalidateProbe()
	}
	return nil
}

func StudioAdmin(owner int, r StudioRequest) (studioView, error) {
	studioLock.Lock()
	defer studioLock.Unlock()
	var v studioView
	if owner <= 0 {
		return v, errStudio
	}
	running := new(XrayService).IsXrayRunning()
	var retireWatch bool
	var plan accessPlan
	defer plan.rollback()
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
		if r.Provider != "" && (providers[r.Provider] == "" || r.ClearOverride) {
			return errStudio
		}
		switch r.Action {
		case "server", "saveServer":
			var admin model.User
			if db.Select("id").First(&admin).Error != nil || admin.Id != owner {
				return errStudio
			}
			if r.Action == "server" {
				return v.previewLegacyServer(db)
			}
			// Older panels use saveServer. Names now belong to subscriptions.
			fallthrough
		case "entry":
			if !studioHost(r.Entry) {
				return errStudio
			}
			p.Entry = r.Entry
		case "policy":
			if !exitCountry.MatchString(r.Country) || r.Provider == "" {
				return errStudio
			}
			if p.Policies[r.Country] != policy {
				for _, n := range v.Nodes {
					if l := p.Lines[n.key]; !n.remoteDNS && l != nil && l.Country == r.Country {
						l.invalidateProbe()
					}
				}
				p.Policies[r.Country] = policy
			}
		case "check", "all":
			for i := range v.Nodes {
				n := &v.Nodes[i]
				if n.canProbe() && (r.Action == "all" || r.ID == n.ID) {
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
				if relayApplying(n.InboundID) {
					return errStudio
				}
				found = true
				if r.Action == "delete" {
					// Retire listeners only after the whole transaction commits.
					// A failed deletion must not leave a live relay disabled.
					if r.DisableFirst {
						q := db.Model(&model.Inbound{}).
							Where("id = ? AND user_id = ? AND node_id IS NULL AND enable = ?", n.InboundID, owner, true).
							Update("enable", false)
						if q.Error != nil || q.RowsAffected != 1 {
							return errStudio
						}
					}
					if removeStudio(db, owner, n) != nil {
						return errStudio
					}
					if err := dropNodeAccess(db, owner, n.ID, v.Grants); err != nil {
						return err
					}
					delete(p.Lines, n.key)
				} else if err := p.editStudioLine(db, owner, n, r); err != nil {
					return err
				}
			}
			if !found {
				return errStudio
			}
		case "link", "create", "assign", "rotate", "toggle", "disable", "enable", "revoke", "rename":
			r.Name = strings.TrimSpace(r.Name)
			if r.Action == "create" || r.Action == "assign" || r.Action == "rename" {
				if !subscriptionName.MatchString(r.Name) {
					return errStudio
				}
				for _, existing := range v.Grants {
					if (r.Action == "create" || existing.ID != r.ID) && strings.EqualFold(existing.Name, r.Name) {
						return errStudio
					}
				}
			}
			if r.Action == "create" {
				if p.Entry == "" {
					if !studioHost(r.Entry) {
						return errStudio
					}
					p.Entry = r.Entry
				}
				g = model.StudioGrant{ID: uuid.NewString(), Owner: owner, Name: r.Name, Enabled: true}
			} else if db.Where("owner = ? AND id = ?", owner, r.ID).First(&g).Error != nil {
				return errStudio
			}
			if r.Action == "assign" || r.Action == "create" {
				// An explicit assignment converts a legacy feed in place. Keep
				// its token and identity, then stage independent credentials below.
				if e = assignStudioScope(&g, r, v.Nodes); e != nil {
					return e
				}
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
			case "enable", "disable":
				g.Enabled = r.Action == "enable"
			case "assign", "rename":
				g.Name = r.Name
			default:
				token = p.newLink(&g)
			}
			retireWatch = r.Action == "revoke" || r.Action == "rotate" || !g.Enabled
			if r.Action != "revoke" {
				e = db.Save(&g).Error
			}
			if e != nil {
				return e
			}
			if r.Action != "rename" {
				if e = plan.reconcile(db, g, v.Nodes, r.Action); e != nil {
					return e
				}
			}
		default:
			return errStudio
		}
		if e = saveProfile(db, owner, p); e != nil {
			return e
		}
		v, _, e = studioRead(db, owner, running, time.Now())
		if e == nil && r.Action == "line" {
			for _, old := range v.Grants {
				if old.Scope == "country" {
					if e = plan.reconcile(db, old, v.Nodes, "line"); e != nil {
						return e
					}
				}
			}
		}
		v.Token = token
		if e == nil && (r.Action == "entry" || r.Action == "saveServer" || g.Scope == "server" && (r.Action == "rotate" || r.Action == "rename")) {
			return v.previewLegacyServer(db)
		}
		return e
	})
	if err != nil {
		return studioView{}, errStudio
	}
	plan.commit()
	// Revoke synchronously under studioLock. A quick re-enable must never
	// preserve an old socket, even inside the change coalescing window.
	if retireWatch {
		revokeStudioGrant(r.ID)
	}
	switch r.Action {
	case "assign", "rename":
		dirtyStudioFeeds(owner, r.ID)
	case "entry", "saveServer", "policy":
		dirtyStudioFeeds(owner, "")
	}
	if r.Action == "check" || r.Action == "all" {
		found := false
		for _, n := range v.Nodes {
			if n.Checking && n.canProbe() && (r.Action == "all" || n.ID == r.ID) {
				manualProbes.Store(n.ID, n.fp)
				found = true
			}
		}
		if !found {
			return studioView{}, errors.New("没有可检测的运行中线路")
		}
	}
	if r.Action == "delete" {
		retireStudioNodeLocked(r.ID)
	}
	if r.Action == "delete" || r.Action == "line" {
		InvalidateSettingKey("xrayTemplateConfig")
		InvalidateSubData()
		InvalidateAllInboundMeta()
	}
	v.ServerTime = time.Now().UnixMilli()
	return v, nil
}

type studioFeedOptions struct {
	includeDynamic  bool
	includeSS       bool
	withCredentials bool
	plan            *accessPlan
}

// Preview and feed use the same scope and health checks. Only the authenticated feed
// receives connection parameters. Keep Nodes limited to the current owner's editable rows.
func studioSubscriptionRows(db *gorm.DB, v studioView, g model.StudioGrant, opts studioFeedOptions) ([]studioRow, error) {
	// Legacy full feeds also carry other panel accounts' connection rows.
	// Their upstream settings and quality reports stay with their owner.
	ownedCount := len(v.Nodes)
	if g.Scope == "server" {
		var others []int
		if e := managedStudioInbounds(db).Distinct("user_id").Where("user_id <> ?", g.Owner).Order("user_id").Pluck("user_id", &others).Error; e != nil {
			return nil, e
		}
		for _, id := range others {
			other, _, e := studioInventory(db, id, v.Running, time.Now())
			if e != nil {
				return nil, e
			}
			v.Nodes = append(v.Nodes, other.Nodes...)
		}
	}
	personal := map[string]model.StudioAccess{}
	if opts.withCredentials && g.Scope != "server" {
		var rows []model.StudioAccess
		if e := db.Where("grant_id = ?", g.ID).Find(&rows).Error; e != nil {
			return nil, e
		}
		for _, a := range rows {
			personal[a.Node] = a
		}
	}
	nodes := []studioRow{}
	for index, n := range v.Nodes {
		// Older plugins reject the complete snapshot on encountering an SS
		// connection. Filter by the actual protocol even when a node is paused.
		if n.inbound == model.Shadowsocks && opts.includeSS {
			n.Protocol = "ss"
		} else if n.inbound != model.VLESS {
			continue
		}
		if !inScope(g, n.studioRow) {
			continue
		}
		n.Observed = n.ResolverCountry
		if opts.includeDynamic && index < ownedCount {
			n.Dynamic = studioDynamicStatus(n, g, v.QualityEnabled)
		}
		if opts.withCredentials && n.Enabled && n.Health == "ready" {
			c := n.credentials
			if g.Scope != "server" {
				a, ok := personal[n.ID]
				var err error
				// Repair legacy or incomplete assignments without ever
				// handing out the owner's credential.
				if !ok {
					a, err = allocateAccess(db, g.ID, n.ID, n.inbound)
					if err != nil {
						return nil, err
					}
				}
				c, err = personalCredentials(c, a)
				parent := gates[n.ID]
				unavailable := parent == nil && currentXrayProcess() != nil || parent != nil && (parent.disabled || parent.blocked)
				if err != nil || unavailable || opts.plan == nil || opts.plan.stage(db, a, g.Owner) != nil {
					n.Health = "offline"
					if n.Dynamic != nil {
						n.Dynamic.CanCheck, n.Dynamic.CanRotate = false, false
					}
					nodes = append(nodes, n.studioRow)
					continue
				}
			}
			if n.inbound == model.Shadowsocks {
				n.Connection = map[string]any{"server": v.Entry, "port": c.Port, "protocol": "ss", "transport": "tcp", "cipher": c.Method, "password": c.Password, "udp": false}
			} else {
				n.Connection = map[string]any{"server": v.Entry, "port": c.Port, "uuid": c.UUID, "sni": c.SNI, "public_key": c.PublicKey, "short_id": c.ShortID, "protocol": "vless", "transport": "tcp", "security": "reality", "flow": "xtls-rprx-vision", "fingerprint": "chrome", "udp": false}
			}
		}
		nodes = append(nodes, n.studioRow)
	}
	return nodes, nil
}

func StudioSnapshot(token string, running bool) (any, error) {
	return StudioSnapshotFor(token, running, "")
}

// StudioSnapshotFor only adds SS when a client explicitly advertises it.
// Token, scope, node health and the 30-minute expiry apply to both profiles.
func StudioSnapshotFor(token string, running bool, protocols string) (any, error) {
	return StudioSnapshotWithFeatures(token, running, protocols, "")
}

func StudioSnapshotWithFeatures(token string, running bool, protocols, features string) (any, error) {
	key, err := studioFeedIdentity(token, protocols, features)
	if err != nil {
		return nil, err
	}
	studioLock.Lock()
	defer studioLock.Unlock()
	view, err := key.snapshotLocked(running)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"schema_version": 1, "server_id": view.server,
		"subscription_name": view.name, "server_name": view.name,
		"generated_at": view.now, "expires_at": view.now.Add(30 * time.Minute),
		"complete": true, "revision": view.revision, "nodes": view.nodes,
	}, nil
}

// Both transports must hash the exact same credential-bearing rows. Only
// the digest and negotiated flags survive the handshake, never the Bearer.
type studioFeedKey struct {
	hash        string
	ss, dynamic bool
}

func studioFeedIdentity(token, protocols, features string) (studioFeedKey, error) {
	if len(token) != 52 {
		return studioFeedKey{}, ErrStudioAuth
	}
	ss := slices.ContainsFunc(strings.Split(protocols, ","), func(s string) bool { return strings.EqualFold(strings.TrimSpace(s), "ss") })
	return studioFeedKey{hash: digest(token), ss: ss, dynamic: features == "dynamic-ip-v1"}, nil
}

type studioFeedSnapshot struct {
	server, name, revision string
	owner                  int
	grant                  string
	legacy                 bool
	now                    time.Time
	nodes                  []studioRow
}

func (key studioFeedKey) snapshotLocked(running bool) (studioFeedSnapshot, error) {
	var result studioFeedSnapshot
	var plan accessPlan
	defer plan.rollback()
	e := studioDB().Transaction(func(db *gorm.DB) error {
		var g model.StudioGrant
		err := db.Clauses(clause.Locking{Strength: "SHARE"}).Where("digest = ? AND enabled = ?", key.hash, true).First(&g).Error
		if database.IsNotFound(err) {
			return ErrStudioAuth
		}
		if err != nil {
			return err
		}
		now := time.Now().UTC().Truncate(time.Second)
		v, _, err := studioInventory(db, g.Owner, running, now)
		if err != nil || !studioHost(v.Entry) {
			return errStudio
		}
		nodes, err := studioSubscriptionRows(db, v, g, studioFeedOptions{includeSS: key.ss, includeDynamic: key.dynamic, withCredentials: true, plan: &plan})
		if err != nil {
			return err
		}
		if g.Scope != "server" {
			v.Server = g.ID
		}
		b, err := json.Marshal([]any{g.Name, nodes})
		if err != nil {
			return err
		}
		result = studioFeedSnapshot{server: v.Server, name: g.Name, revision: digest(string(b)), owner: g.Owner, grant: g.ID, legacy: g.Scope == "server", now: now, nodes: nodes}
		return nil
	})
	if e == nil {
		plan.commit()
	}
	return result, e
}

func (n studioItem) canProbe() bool { return n.Health == "ready" || n.Health == "paused" }
