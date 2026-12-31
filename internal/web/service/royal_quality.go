package service

import "gorm.io/gorm"

// RoyalQualityEnabled is an owner preference, outside DNS and subscription
// policy. Old profiles omit QualityDisabled so the default is enabled.
func RoyalQualityEnabled(owner int, enabled *bool) (bool, error) {
	if owner <= 0 {
		return false, errStudio
	}
	if enabled == nil {
		p, err := getProfile(studioDB(), owner)
		return err == nil && !p.QualityDisabled, err
	}
	studioLock.Lock()
	defer studioLock.Unlock()
	err := studioDB().Transaction(func(db *gorm.DB) error {
		p, e := getProfile(db, owner)
		if e != nil {
			return e
		}
		p.QualityDisabled = !*enabled
		if p.QualityDisabled {
			for _, line := range p.Lines {
				if line != nil {
					line.Quality = nil
				}
			}
		}
		return saveProfile(db, owner, p)
	})
	if err != nil {
		return false, err
	}
	if !*enabled {
		royalPreviews.Lock()
		for k, v := range royalPreviews.byKey {
			if v.owner == owner {
				v.quality = nil
				royalPreviews.byKey[k] = v
			}
		}
		royalPreviews.Unlock()
	}
	dirtyStudioFeeds(owner, "")
	return *enabled, nil
}
