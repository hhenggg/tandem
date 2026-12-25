package config

import (
	"strings"
	"testing"
)

// The secrets here are made up.
const (
	testHook  = "https://hooks.example.com/services/fake-hook"
	testToken = "123456:fake-Token_1"
)

func setNotifyEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TANDEM_TEST_HOOK", testHook)
	t.Setenv("TANDEM_TEST_TOKEN", testToken)
	t.Setenv("TANDEM_TEST_CHAT", "-1001234567890")
	t.Setenv("TANDEM_TEST_BAD", "hunter2")
	t.Setenv("TANDEM_TEST_EMPTY", "")
}

func TestLoadNotify(t *testing.T) {
	setNotifyEnv(t)
	slack := Slack{WebhookURL: testHook}
	telegram := func(chat string) Notify {
		return Notify{Telegram: Telegram{BotToken: testToken, ChatID: chat}}
	}
	withChat := func(chat string) string {
		return `notify: {telegram: {bot_token: "${TANDEM_TEST_TOKEN}", chat_id: ` + chat + `}}`
	}

	tests := []struct {
		name  string
		extra string
		want  Notify
	}{
		{"all set", `notify:
    slack:
      webhook_url: ${TANDEM_TEST_HOOK}
    telegram:
      bot_token: ${TANDEM_TEST_TOKEN}
      chat_id: ${TANDEM_TEST_CHAT}`, Notify{Slack: slack, Telegram: telegram("-1001234567890").Telegram}},
		{"only slack", `notify: {slack: {webhook_url: "${TANDEM_TEST_HOOK}"}}`, Notify{Slack: slack}},
		{"negative chat id", withChat("-1001234567890"), telegram("-1001234567890")},
		{"positive chat id", withChat("42"), telegram("42")},
		{"quoted chat id", withChat(`"-42"`), telegram("-42")},
		{"chat name", withChat(`"@my_channel"`), telegram("@my_channel")},
		{"left out", "", Notify{}},
		{"empty", "notify:", Notify{}},
		{"empty block", "notify: {}", Notify{}},
		{"empty slack", "notify: {slack: }", Notify{}},
		{"empty slack block", "notify: {slack: {}}", Notify{}},
		{"empty telegram", "notify: {telegram: }", Notify{}},
		{"empty values", `notify: {slack: {webhook_url: ""}, telegram: {bot_token: , chat_id: }}`, Notify{}},
		{"empty placeholders", `notify: {slack: {webhook_url: "${TANDEM_TEST_EMPTY}"}, telegram: {bot_token: "${TANDEM_TEST_EMPTY}", chat_id: "${TANDEM_TEST_EMPTY}"}}`, Notify{}},
		{"empty default", `notify: {slack: {webhook_url: "${TANDEM_TEST_NONE:-}"}}`, Notify{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(writeCompose(t, top+"  "+tt.extra))
			if err != nil {
				t.Fatal(err)
			}
			if got.Notify != tt.want {
				t.Errorf("got %+v, want %+v", got.Notify, tt.want)
			}
		})
	}
}

func TestLoadNotifyErrors(t *testing.T) {
	setNotifyEnv(t)
	const (
		hookFormat  = "notify.slack.webhook_url must be an address that starts with https://"
		tokenFormat = "notify.telegram.bot_token must be a bot token from @BotFather, such as 123456:ABC-DEF"
		chatFormat  = `notify.telegram.chat_id must be a number such as -1001234567890, or a name such as "@mychannel"`
		hookSecret  = "notify.slack.webhook_url is a secret, use a placeholder such as ${SLACK_WEBHOOK_URL}"
		tokenSecret = "notify.telegram.bot_token is a secret, use a placeholder such as ${TELEGRAM_BOT_TOKEN}"
		both        = "notify.telegram needs both bot_token and chat_id"
	)
	tests := []struct {
		name    string
		extra   string // starts on line 4
		wantErr string
	}{
		{"notify is text", "notify: hunter2", "line 4: notify must be a block of settings"},
		{"notify is a list", "notify: [a]", "line 4: notify must be a block of settings"},
		{"slack is a secret", "notify:\n    slack: " + testHook, "line 5: notify.slack must be a block of settings"},
		{"telegram is a secret", "notify:\n    telegram: " + testToken, "line 5: notify.telegram must be a block of settings"},
		{"unknown in notify", "notify:\n    discord: {}", `line 5: unknown setting "discord" in notify`},
		{"unknown in slack", "notify:\n    slack: {discord: 1}", `line 5: unknown setting "discord" in notify.slack`},
		{"unknown in telegram", "notify:\n    telegram: {discord: 1}", `line 5: unknown setting "discord" in notify.telegram`},
		{"no space in slack", "notify: {slack: {webhook_url:" + testHook + "}}", `line 4: a setting in notify.slack needs a space after its ":"`},
		{"no space in telegram", "notify: {telegram: {bot_token:" + testToken + "}}", `line 4: a setting in notify.telegram needs a space after its ":"`},
		{"hook is a list", "notify: {slack: {webhook_url: [a]}}", "line 4: notify.slack.webhook_url must be text"},
		{"http hook", `notify: {slack: {webhook_url: "http://example.com/${TANDEM_TEST_BAD}"}}`, "line 4: " + hookFormat},
		{"bad hook", `notify: {slack: {webhook_url: "${TANDEM_TEST_BAD}"}}`, "line 4: " + hookFormat},
		{"hook without host", `notify: {slack: {webhook_url: "https:///${TANDEM_TEST_BAD}"}}`, "line 4: " + hookFormat},
		{"hook with space", `notify: {slack: {webhook_url: "https://a.com/ ${TANDEM_TEST_BAD}"}}`, "line 4: " + hookFormat},
		{"bad token", `notify: {telegram: {bot_token: "${TANDEM_TEST_BAD}", chat_id: 1}}`, "line 4: " + tokenFormat},
		{"bad chat id", "notify:\n    telegram:\n      bot_token: ${TANDEM_TEST_TOKEN}\n      chat_id: ${TANDEM_TEST_BAD}", "line 7: " + chatFormat},
		{"chat id zero", `notify: {telegram: {chat_id: 0}}`, "line 4: " + chatFormat},
		{"typed hook", "notify: {slack: {webhook_url: " + testHook + "}}", "line 4: " + hookSecret},
		{"typed bad hook", "notify: {slack: {webhook_url: hunter2}}", "line 4: " + hookSecret},
		{"typed token", `notify: {telegram: {bot_token: "` + testToken + `", chat_id: 1}}`, "line 4: " + tokenSecret},
		{"unset placeholder", `notify: {slack: {webhook_url: "${TANDEM_TEST_NONE}"}}`, "line 4: notify.slack.webhook_url uses ${TANDEM_TEST_NONE}, but TANDEM_TEST_NONE is not set"},
		{"only token", "notify:\n    telegram:\n      bot_token: ${TANDEM_TEST_TOKEN}\n      chat_id:", "line 6: " + both},
		{"only chat id", "notify:\n    telegram:\n      chat_id: 1", "line 6: " + both},
		{"misspelled chat id", "notify:\n    telegram:\n      bot_token: ${TANDEM_TEST_TOKEN}\n      chatid: 1", `line 7: unknown setting "chatid" in notify.telegram`},
		{"several", `notify:
    email: a
    slack:
      webhook_url: hunter2
      channel: b
    telegram:
      bot_token: ${TANDEM_TEST_BAD}`, `line 5: unknown setting "email" in notify
line 8: unknown setting "channel" in notify.slack
line 7: ` + hookSecret + `
line 10: ` + tokenFormat},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := loadProblems(t, top+"  "+tt.extra)
			if got != tt.wantErr {
				t.Errorf("got error %q, want %q", got, tt.wantErr)
			}
			for _, secret := range []string{"hunter2", "fake-", "config."} {
				if strings.Contains(got, secret) {
					t.Errorf("got error %q, want it not to contain %q", got, secret)
				}
			}
		})
	}
}

// An alias must not hide a secret that is typed into the file.
func TestLoadNotifyTypedSecretInAnchor(t *testing.T) {
	got := loadProblems(t, "x-hook: &hook "+testHook+"\nx-tandem:\n  app: a\n  server: s\n  notify:\n    slack: {webhook_url: *hook}")
	want := "line 6: notify.slack.webhook_url is a secret, use a placeholder such as ${SLACK_WEBHOOK_URL}"
	if got != want {
		t.Errorf("got error %q, want %q", got, want)
	}
}
