package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"github.com/mhsanaei/3x-ui/v3/internal/xray"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf"
	"gorm.io/gorm"
)

// Every public personal port has exactly one credential. Keep a socket boundary
// per grant so closing a single subscriber never restarts Xray or kicks a peer.
// All registry access is serialized by studioLock. No secrets in admin views.
type accessKey struct{ grant, node string }
type accessEndpoint struct {
	gate     *studioGate
	cancel   context.CancelFunc
	instance *core.Instance
	access   model.StudioAccess
}

var accessEndpoints = map[accessKey]*accessEndpoint{}

func (ep *accessEndpoint) close() {
	ep.gate.retire()
	ep.cancel()
	_ = ep.instance.Close()
}

func cutAccess(keep func(accessKey) bool) {
	for k, ep := range accessEndpoints {
		if !keep(k) {
			delete(accessEndpoints, k)
			ep.close()
		}
	}
}

func personalCredentials(c RelayResult, a model.StudioAccess) (RelayResult, error) {
	if a.Port < 1 || a.Port > 65535 || a.Port == c.Port || a.Secret == "" {
		return RelayResult{}, errStudio
	}
	c.Port = a.Port
	if c.Method == relaySSMethod && c.Password != "" && a.Secret != c.Password && len(a.Secret) == 26 && a.ShortID == "" {
		c.Password = a.Secret
	} else if c.UUID != "" && c.Method == "" && c.UUID != a.Secret && uuid.Validate(a.Secret) == nil && len(a.ShortID) == 16 {
		c.UUID, c.ShortID = a.Secret, a.ShortID
	} else {
		return RelayResult{}, errStudio
	}
	return c, nil
}

// An isolated in-process Xray authenticates the personal link and can forward
// only to the original managed endpoint over loopback. It inherits the original
// route, DNS latch, traffic accounting and fail-closed residential outbound.
func newAccessEndpoint(db *gorm.DB, parent *studioGate, a model.StudioAccess) (*accessEndpoint, error) {
	in := parent.inbound
	primary, err := studioCredentials(model.Inbound{Protocol: model.Protocol(in.Protocol), Port: in.Port, Settings: string(in.Settings), StreamSettings: string(in.StreamSettings)})
	if err != nil {
		return nil, errStudio
	}
	c, err := personalCredentials(primary, a)
	if err != nil {
		return nil, err
	}
	ob, err := studioOutbound(primary)
	if err != nil {
		return nil, err
	}
	var host string
	if len(in.Listen) > 0 && json.Unmarshal(in.Listen, &host) != nil {
		return nil, errStudio
	}
	if host != "" && host != "0.0.0.0" && host != "::" && host != "127.0.0.1" {
		return nil, errStudio
	}
	if c.Method == relaySSMethod {
		in.Settings, _ = json.Marshal(map[string]any{"method": relaySSMethod, "password": c.Password, "network": "tcp"})
	} else {
		in.Settings, _ = json.Marshal(map[string]any{"decryption": "none", "clients": []any{map[string]string{"id": c.UUID, "flow": "xtls-rprx-vision"}}})
		var stream struct {
			RealitySettings struct {
				Target, Dest json.RawMessage
				PrivateKey   string
			}
		}
		if json.Unmarshal(in.StreamSettings, &stream) != nil {
			return nil, errStudio
		}
		target := stream.RealitySettings.Target
		if len(target) == 0 {
			target = stream.RealitySettings.Dest
		}
		in.StreamSettings, _ = json.Marshal(map[string]any{"network": "tcp", "security": "reality", "realitySettings": map[string]any{
			"target": target, "serverNames": []string{c.SNI}, "privateKey": stream.RealitySettings.PrivateKey, "shortIds": []string{c.ShortID},
		}})
	}
	l, err := net.Listen("tcp", net.JoinHostPort(host, strconv.Itoa(a.Port)))
	if err != nil {
		return nil, errStudio
	}
	defer func() {
		if l != nil {
			l.Close()
		}
	}()
	local, err := studioLocalSocket(db)
	if err != nil {
		return nil, errStudio
	}
	addr := local.Addr().String()
	in.Listen = []byte(`"127.0.0.1"`)
	in.Port = local.Addr().(*net.TCPAddr).Port
	local.Close()
	raw, err := json.Marshal(map[string]any{"log": map[string]string{"loglevel": "none"}, "inbounds": []xray.InboundConfig{in}, "outbounds": []any{ob}})
	var cfg conf.Config
	if err != nil || json.Unmarshal(raw, &cfg) != nil {
		return nil, errStudio
	}
	built, err := cfg.Build()
	if err != nil {
		return nil, errStudio
	}
	ctx, cancel := context.WithCancel(context.Background())
	instance, err := core.NewWithContext(ctx, built)
	if err != nil {
		cancel()
		return nil, errStudio
	}
	if instance.Start() != nil {
		cancel()
		instance.Close()
		return nil, errStudio
	}
	g := &studioGate{listener: l, network: "tcp4", socket: addr, active: map[net.Conn]bool{}}
	l = nil
	return &accessEndpoint{gate: g, instance: instance, cancel: cancel, access: a}, nil
}

// Stage additions before committing the database. Existing sockets are untouched
// on a failed edit. Publish only after commit, and retire removed credentials first.
type accessPlan struct {
	remove []accessKey
	add    map[accessKey]*accessEndpoint
}

func (p *accessPlan) rollback() {
	for _, ep := range p.add {
		ep.close()
	}
}
func (p *accessPlan) commit() {
	for _, k := range p.remove {
		if ep := accessEndpoints[k]; ep != nil {
			delete(accessEndpoints, k)
			ep.close()
		}
	}
	for k, ep := range p.add {
		accessEndpoints[k] = ep
		go ep.gate.serve()
	}
	p.add = nil
}

func (p *accessPlan) stage(db *gorm.DB, a model.StudioAccess, owner int) error {
	parent := gates[a.Node]
	if parent == nil || parent.blocked || parent.disabled {
		return nil
	}
	if parent.inbound.StudioOwner != owner {
		return errStudio
	}
	k := accessKey{a.GrantID, a.Node}
	if ep := accessEndpoints[k]; ep != nil {
		if ep.access == a {
			return nil
		}
		p.remove = append(p.remove, k)
	}
	ep, err := newAccessEndpoint(db, parent, a)
	if err != nil {
		return err
	}
	if p.add == nil {
		p.add = make(map[accessKey]*accessEndpoint)
	}
	p.add[k] = ep
	return nil
}

// Reserve ports in the same transaction as the new node, so they are
// visible before the first sync. Only enabled grants start listeners when
// the core applies the new configuration.
func allocateAutomaticAccess(db *gorm.DB, in model.Inbound, node string) error {
	var ids []string
	if err := db.Model(&model.StudioGrant{}).Where("owner = ? AND scope = ?", in.UserId, "all_nodes").Pluck("id", &ids).Error; err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := allocateAccess(db, id, node, in.Protocol); err != nil {
			return err
		}
	}
	return nil
}

func allocateAccess(db *gorm.DB, grantID, node string, protocol model.Protocol) (model.StudioAccess, error) {
	a := model.StudioAccess{GrantID: grantID, Node: node}
	switch protocol {
	case model.VLESS:
		a.Secret = uuid.NewString()
		var sid [8]byte
		rand.Read(sid[:])
		a.ShortID = hex.EncodeToString(sid[:])
	case model.Shadowsocks:
		a.Secret = rand.Text()[:26]
	default:
		return a, errStudio
	}
	for range 20 {
		l, err := net.Listen("tcp", ":0")
		if err != nil {
			return a, errStudio
		}
		a.Port = l.Addr().(*net.TCPAddr).Port
		conflict, err := checkPortConflictTx(db, &model.Inbound{Protocol: protocol, Port: a.Port}, 0)
		l.Close()
		if err != nil {
			return a, err
		}
		if conflict == nil {
			return a, db.Create(&a).Error
		}
	}
	return a, errStudio
}

// A removed membership never regains the old secret, even if re-assigned.
func (p *accessPlan) reconcile(db *gorm.DB, g model.StudioGrant, nodes []studioItem, action string) error {
	if g.Scope == "server" {
		return nil
	}
	// A cutoff must succeed even if the grant has lost a membership row or
	// no free TCP ports remain. Retire by grant ID, not by enumerating DB rows.
	if !g.Enabled || action == "rotate" || action == "revoke" {
		for k := range accessEndpoints {
			if k.grant == g.ID {
				p.remove = append(p.remove, k)
			}
		}
		if action == "revoke" {
			return db.Where("grant_id = ?", g.ID).Delete(&model.StudioAccess{}).Error
		}
		if action == "disable" || action == "toggle" {
			return nil
		}
	}
	desired := map[string]studioItem{}
	for _, n := range nodes {
		if inScope(g, n.studioRow) {
			desired[n.ID] = n
		}
	}
	for k := range accessEndpoints {
		if _, retain := desired[k.node]; k.grant == g.ID && !retain {
			p.remove = append(p.remove, k)
		}
	}
	var old []model.StudioAccess
	if err := db.Where("grant_id = ?", g.ID).Find(&old).Error; err != nil {
		return err
	}
	for _, a := range old {
		_, retain := desired[a.Node]
		if !retain || action == "rotate" {
			if err := db.Delete(&a).Error; err != nil {
				return err
			}
			continue
		}
		delete(desired, a.Node)
		if g.Enabled {
			if err := p.stage(db, a, g.Owner); err != nil {
				return err
			}
		}
	}
	for _, n := range desired {
		a, err := allocateAccess(db, g.ID, n.ID, n.inbound)
		if err != nil {
			return err
		}
		if g.Enabled {
			if err = p.stage(db, a, g.Owner); err != nil {
				return err
			}
		}
	}
	return nil
}

func dropNodeAccess(db *gorm.DB, owner int, node string, grants []model.StudioGrant) error {
	for _, g := range grants {
		if g.Scope != "selected" {
			continue
		}
		var ids []string
		for _, id := range strings.Split(g.Filter, ",") {
			if id != node {
				ids = append(ids, id)
			}
		}
		if next := strings.Join(ids, ","); next != g.Filter {
			if err := db.Model(&g).Where("owner = ?", owner).Update("filter", next).Error; err != nil {
				return err
			}
		}
	}
	return db.Where("node = ?", node).Delete(&model.StudioAccess{}).Error
}

// Reload only authorized rows. A lost personal port must never prevent other
// users from starting or cause a fallback to the administrator's credentials.
func restoreAccessLocked(node string) {
	db := studioDB()
	var rows []model.StudioAccess
	if node != "" {
		db = db.Where("node = ?", node)
	}
	if db.Find(&rows).Error != nil || len(rows) == 0 {
		return
	}
	var grants []model.StudioGrant
	if studioDB().Where("enabled = ?", true).Find(&grants).Error != nil {
		return
	}
	enabled := map[string]model.StudioGrant{}
	for _, g := range grants {
		if g.Scope != "server" {
			enabled[g.ID] = g
		}
	}
	profiles := map[int]profile{}
	for _, a := range rows {
		g, ok := enabled[a.GrantID]
		parent := gates[a.Node]
		if !ok || parent == nil || parent.disabled || parent.blocked || parent.inbound.StudioOwner != g.Owner {
			continue
		}
		item := studioRow{ID: a.Node, Kind: "residential"}
		if parent.inbound.Tag == "in-server-direct" || parent.inbound.Tag == "in-hk-direct" {
			item.Kind = "server_direct"
		}
		if g.Scope == "country" {
			if _, ok := profiles[g.Owner]; !ok {
				p, err := getProfile(studioDB(), g.Owner)
				if err != nil {
					continue
				}
				profiles[g.Owner] = p
			}
			if l := profiles[g.Owner].Lines[a.Node]; l != nil {
				item.Country = l.Country
			}
		}
		if !inScope(g, item) {
			continue
		}
		var plan accessPlan
		if plan.stage(studioDB(), a, g.Owner) == nil {
			plan.commit()
		}
	}
}

func grantPorts(db *gorm.DB, grants []model.StudioGrant) error {
	byID := map[string]*model.StudioGrant{}
	var ids []string
	for i := range grants {
		if grants[i].Scope == "server" {
			continue
		}
		byID[grants[i].ID] = &grants[i]
		ids = append(ids, grants[i].ID)
	}
	if len(ids) == 0 {
		return nil
	}
	var rows []model.StudioAccess
	if err := db.Select("grant_id", "node", "port").Where("grant_id IN ?", ids).Find(&rows).Error; err != nil {
		return err
	}
	for _, a := range rows {
		if g := byID[a.GrantID]; g != nil {
			if g.Ports == nil {
				g.Ports = map[string]int{}
			}
			g.Ports[a.Node] = a.Port
		}
	}
	return nil
}
