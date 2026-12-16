package tgbot

import (
	"strings"
	"testing"

	"github.com/mymmrac/telego"

	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/database/model"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/service"
	"github.com/WeIbSchatten/We1ssBoard/v3/internal/web/service/portal"
)

func newRestrictedBot(t *testing.T, directory bool) portalBotEnv {
	t.Helper()
	env := newPortalBot(t, true, true, "")
	if directory {
		if err := portal.New(&service.SettingService{}).MarkDirectory(map[string]string{ownerMail: ""}); err != nil {
			t.Fatal(err)
		}
	}
	if err := database.GetDB().Create(&model.Setting{Key: "portalRestrictDirectory", Value: "true"}).Error; err != nil {
		t.Fatal(err)
	}
	return env
}

func TestDirectoryClientGetsNoLinks(t *testing.T) {
	for _, action := range []string{"client_sub_links", "client_individual_links", "client_qr_links"} {
		t.Run(action, func(t *testing.T) {
			env := newRestrictedBot(t, true)
			tapClientLinks(t, env.tb, ownerTgID, action+" "+ownerMail)
			texts := env.texts()
			if len(texts) != 1 || !strings.Contains(texts[0], "We1ssConnect") || !strings.Contains(texts[0], "/portal") {
				t.Fatalf("messages = %q, want one pointing to We1ssConnect and the portal address", texts)
			}
			if strings.Contains(texts[0], "sub-owned") || strings.Contains(texts[0], "vless://") {
				t.Fatalf("message reveals the subscription: %q", texts[0])
			}
		})
	}
}

// An old database can hold an unmarked client on a directory client's subId; its links carry the same keys.
func TestDirectoryClientGetsNoLinksThroughSharedSubID(t *testing.T) {
	env := newRestrictedBot(t, false)
	marked := &model.ClientRecord{Email: "dir.user", SubID: "sub-owned", Enable: true, DirectoryManaged: true}
	if err := database.GetDB().Create(marked).Error; err != nil {
		t.Fatal(err)
	}
	tapClientLinks(t, env.tb, ownerTgID, "client_sub_links "+ownerMail)
	if texts := env.texts(); len(texts) != 1 || strings.Contains(texts[0], "sub-owned") || !strings.Contains(texts[0], "We1ssConnect") {
		t.Fatalf("messages = %q, want only the We1ssConnect address", texts)
	}
}

func TestDirectoryRestrictionKeepsOtherBotLinks(t *testing.T) {
	t.Run("ordinary client", func(t *testing.T) {
		env := newRestrictedBot(t, false)
		tapClientLinks(t, env.tb, ownerTgID, "client_sub_links "+ownerMail)
		if texts := env.texts(); len(texts) != 1 || !strings.Contains(texts[0], "sub-owned") {
			t.Fatalf("ordinary client got %q, want its subscription link", texts)
		}
	})
	t.Run("admin", func(t *testing.T) {
		env := newRestrictedBot(t, true)
		env.tb.answerCallback(&telego.CallbackQuery{
			ID: "q1", From: telego.User{ID: 1}, Data: "client_sub_links " + ownerMail,
			Message: &telego.Message{Chat: telego.Chat{ID: 1}},
		}, true)
		if texts := env.texts(); len(texts) == 0 || !strings.Contains(strings.Join(texts, "\n"), "sub-owned") {
			t.Fatalf("admin got %q, want the client's subscription link", texts)
		}
	})
}
