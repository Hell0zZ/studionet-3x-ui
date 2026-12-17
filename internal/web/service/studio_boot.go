package service

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/mhsanaei/3x-ui/v3/internal/config"
	"github.com/mhsanaei/3x-ui/v3/internal/database"
	"github.com/mhsanaei/3x-ui/v3/internal/database/model"
	"gorm.io/gorm"
)

var studioBackupLock sync.Mutex

// StudioBackup takes a consistent SQLite snapshot including the Xray template and grants.
func StudioBackup() error {
	studioBackupLock.Lock()
	defer studioBackupLock.Unlock()
	if database.IsPostgres() {
		return errStudio
	}
	dir := filepath.Join(config.GetDBFolderPath(), "studio-backups")
	if e := os.MkdirAll(dir, 0700); e != nil {
		return e
	}
	if e := os.Chmod(dir, 0700); e != nil {
		return e
	}
	path := filepath.Join(dir, time.Now().UTC().Format("20060102T150405.000000000")+".db")
	if e := database.BackupSQLite(path); e != nil {
		return e
	}
	if e := os.Chmod(path, 0600); e != nil {
		return e
	}
	files, e := filepath.Glob(filepath.Join(dir, "*.db"))
	if e != nil {
		return e
	}
	for len(files) > 5 {
		if e = os.Remove(files[0]); e != nil {
			return e
		}
		files = files[1:]
	}
	return nil
}

// A deliberate clone requires the source identity. Repeated starts must never reset it twice.
func InitStudio(source string) error {
	studioLock.Lock()
	defer studioLock.Unlock()
	return studioDB().Transaction(func(db *gorm.DB) error {
		var inst model.StudioInstance
		e := db.First(&inst, 1).Error
		if database.IsNotFound(e) {
			if source != "" {
				return errStudio
			}
			if e = db.Create(&model.StudioInstance{ID: 1, Server: uuid.NewString()}).Error; e != nil {
				return e
			}
			// Only migrate the older quick-relay convention, never arbitrary panel inbounds.
			var rows []model.Inbound
			if e = db.Where("node_id IS NULL AND protocol = ? AND (tag LIKE ? OR tag = ?)", model.VLESS, "in-relay-%", "in-server-direct").Find(&rows).Error; e != nil {
				return e
			}
			if len(rows) == 0 {
				return nil
			}
			var setting model.Setting
			if e = db.First(&setting, "key = ?", "xrayTemplateConfig").Error; database.IsNotFound(e) {
				return nil
			} else if e != nil {
				return e
			}
			for _, in := range rows {
				var v struct{ Clients []model.Client }
				if json.Unmarshal([]byte(in.Settings), &v) != nil || len(v.Clients) != 1 || !strings.HasPrefix(v.Clients[0].Email, "relay-") || len(v.Clients[0].Email) != 18 {
					continue
				}
				if _, err := studioCredentials(in); err != nil {
					continue
				}
				var count int64
				if err := db.Model(&model.StudioBinding{}).Where("inbound = ?", in.Id).Count(&count).Error; err != nil {
					return err
				}
				if count == 0 {
					if err := bindStudio(db, in, v.Clients[0].Email, UnwrapXrayTemplateConfig(setting.Value), RelayRequest{}); err != nil && err != errStudio {
						return err
					}
				}
			}
			return nil
		}
		if e != nil || source == "" {
			return e
		}
		if inst.CloneSource == source {
			return nil
		}
		if inst.Server != source {
			return errStudio
		}
		if e = db.Where("1=1").Delete(&model.StudioAccess{}).Error; e != nil {
			return e
		}
		if e = db.Where("1=1").Delete(&model.StudioGrant{}).Error; e != nil {
			return e
		}
		var owners []int
		if e = db.Model(&model.StudioProfile{}).Pluck("owner", &owners).Error; e != nil {
			return e
		}
		// Keep line IDs, selected countries and DNS policies. The clone has its own
		// public entry, signing key and probe history, including for legacy links.
		for _, owner := range owners {
			p, err := getProfile(db, owner)
			if err != nil {
				return err
			}
			p.ServerName, p.Entry, p.LinkKey, p.Nonces = "", "", "", nil
			for _, l := range p.Lines {
				if l != nil {
					l.invalidateProbe()
				}
			}
			if e = saveProfile(db, owner, p); e != nil {
				return e
			}
		}
		inst.CloneSource = source
		inst.Server = uuid.NewString()
		return db.Save(&inst).Error
	})
}
