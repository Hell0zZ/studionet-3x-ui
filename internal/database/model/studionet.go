package model

// Kept outside panel settings so exports of ordinary settings cannot expose grants.
type StudioInstance struct {
	ID          int `gorm:"primaryKey;autoIncrement:false"`
	Server      string
	CloneSource string
}
type StudioGrant struct {
	Ports   map[string]int `gorm:"-" json:",omitempty"`
	CanCopy bool           `gorm:"-"`
	ID      string         `gorm:"primaryKey"`
	Owner   int            `json:"-" gorm:"index"`
	Digest  string         `json:"-" gorm:"uniqueIndex"`
	Name    string
	Scope   string
	Filter  string
	Enabled bool
}

// StudioAccess owns one revocable TCP endpoint per subscription and node.
// Neither the grant token nor a node's administrator secret is stored here.
type StudioAccess struct {
	GrantID string `gorm:"primaryKey"`
	Node    string `gorm:"primaryKey;index"`
	Port    int    `gorm:"uniqueIndex"`
	Secret  string `json:"-"`
	ShortID string `json:"-"`
}
type StudioProfile struct {
	Owner int `gorm:"primaryKey;autoIncrement:false"`
	Data  string
}

// A generated resource carries an explicit ownership record, independent of its display name.
type StudioBinding struct {
	Inbound                  int    `gorm:"primaryKey;autoIncrement:false"`
	Node                     string `gorm:"uniqueIndex"`
	Tag, Email, OutboundHash string
}
