package portal

import (
	"strings"

	"gorm.io/gorm"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
)

// MarkDirectory marks every client whose login the directory returned and stores its address.
// Clients missing from mailByLogin keep their mark: leaving the company must not reopen the link.
func (s *Service) MarkDirectory(mailByLogin map[string]string) error {
	mails := make(map[string]string, len(mailByLogin))
	for login, mail := range mailByLogin {
		mails[strings.ToLower(login)] = strings.TrimSpace(mail)
	}
	return database.GetDB().Transaction(func(tx *gorm.DB) error {
		var recs []model.ClientRecord
		if err := tx.Select("id", "email", "directory_managed", "directory_email").Find(&recs).Error; err != nil {
			return err
		}
		for _, rec := range recs {
			mail, ok := mails[strings.ToLower(rec.Email)]
			if !ok || (rec.DirectoryManaged && rec.DirectoryEmail == mail) {
				continue
			}
			if err := setDirectory(tx, rec.Id, true, mail); err != nil {
				return err
			}
		}
		return nil
	})
}

// ClearDirectory turns a client back into an ordinary one until the next sync finds its login again.
func (s *Service) ClearDirectory(clientID int) error {
	return setDirectory(database.GetDB(), clientID, false, "")
}

func setDirectory(tx *gorm.DB, clientID int, managed bool, mail string) error {
	return tx.Model(&model.ClientRecord{}).Where("id = ?", clientID).
		Updates(map[string]any{"directory_managed": managed, "directory_email": mail}).Error
}

// markDirectoryLogin marks a client the directory has just authenticated, ahead of the next sync.
func markDirectoryLogin(rec *model.ClientRecord) error {
	if rec.DirectoryManaged {
		return nil
	}
	if err := setDirectory(database.GetDB(), rec.Id, true, rec.DirectoryEmail); err != nil {
		return err
	}
	rec.DirectoryManaged = true
	return nil
}

// Restricted tells whether the client may use its subscription only inside We1ssConnect.
func (s *Service) Restricted(rec *model.ClientRecord) (bool, error) {
	if !rec.DirectoryManaged {
		return false, nil
	}
	return s.Settings.GetPortalRestrictDirectory()
}

// RestrictedSubID tells whether any client of the subscription is restricted.
func (s *Service) RestrictedSubID(subID string) (bool, error) {
	ids, err := s.restrictedIDs(subID)
	return len(ids) > 0, err
}

func (s *Service) restrictedIDs(subID string) (map[int]struct{}, error) {
	var recs []model.ClientRecord
	if err := database.GetDB().Select("id", "directory_managed").
		Where("sub_id = ? AND directory_managed = ?", subID, true).Find(&recs).Error; err != nil {
		return nil, err
	}
	ids := map[int]struct{}{}
	for i := range recs {
		restricted, err := s.Restricted(&recs[i])
		if err != nil {
			return nil, err
		}
		if restricted {
			ids[recs[i].Id] = struct{}{}
		}
	}
	return ids, nil
}
