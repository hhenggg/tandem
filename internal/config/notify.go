package config

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Notify holds where Tandem sends its messages. It holds secrets, so never
// print it.
type Notify struct {
	Slack    Slack
	Telegram Telegram
}

// Slack holds the Slack settings.
type Slack struct {
	WebhookURL string // "" when Slack is off
}

// Telegram holds the Telegram settings. Both are "" when Telegram is off.
type Telegram struct {
	BotToken string
	ChatID   string // text, as it can be a number or a @name
}

// notifySettings is the notify block as written.
type notifySettings struct {
	Slack    yaml.Node `yaml:"slack"`
	Telegram yaml.Node `yaml:"telegram"`
	// Node.Decode has no strict mode, so unknown settings are collected here.
	Unknown map[string]yaml.Node `yaml:",inline"`
}

// slackSettings is the slack block as written.
type slackSettings struct {
	WebhookURL yaml.Node            `yaml:"webhook_url"`
	Unknown    map[string]yaml.Node `yaml:",inline"`
}

// telegramSettings is the telegram block as written.
type telegramSettings struct {
	BotToken yaml.Node            `yaml:"bot_token"`
	ChatID   yaml.Node            `yaml:"chat_id"`
	Unknown  map[string]yaml.Node `yaml:",inline"`
}

// These match the values of the notify settings.
var (
	webhookURL = regexp.MustCompile(`^https://[^\s/?#]+\S*$`)
	botToken   = regexp.MustCompile(`^[0-9]+:[A-Za-z0-9_-]+$`)
	chatID     = regexp.MustCompile(`^(-?[1-9][0-9]*|@[A-Za-z0-9_]+)$`)
)

// readNotify reads the notify block.
func readNotify(env environment, node *yaml.Node) (Notify, []error) {
	var notify Notify
	var written notifySettings
	problems := decodeProblems(node.Decode(&written), "")
	problems = append(problems, unknownSettings(written.Unknown, "notify")...)

	var slack slackSettings
	problems = append(problems, decodeProblems(written.Slack.Decode(&slack), "")...)
	problems = append(problems, unknownSettings(slack.Unknown, "notify.slack")...)
	problems = append(problems, readNotifyValue(env, &slack.WebhookURL, "notify.slack.webhook_url",
		webhookURL, "an address that starts with https://", "${SLACK_WEBHOOK_URL}", &notify.Slack.WebhookURL))

	var telegram telegramSettings
	telegramProblems := decodeProblems(written.Telegram.Decode(&telegram), "")
	telegramProblems = append(telegramProblems, unknownSettings(telegram.Unknown, "notify.telegram")...)
	telegramProblems = append(telegramProblems,
		readNotifyValue(env, &telegram.BotToken, "notify.telegram.bot_token",
			botToken, "a bot token from @BotFather, such as 123456:ABC-DEF", "${TELEGRAM_BOT_TOKEN}", &notify.Telegram.BotToken),
		readNotifyValue(env, &telegram.ChatID, "notify.telegram.chat_id",
			chatID, `a number such as -1001234567890, or a name such as "@mychannel"`, "", &notify.Telegram.ChatID))

	// A bad or misspelled setting would also look missing.
	if errors.Join(telegramProblems...) == nil && (notify.Telegram.BotToken == "") != (notify.Telegram.ChatID == "") {
		line := telegram.BotToken.Line
		if notify.Telegram.BotToken == "" {
			line = telegram.ChatID.Line
		}
		telegramProblems = append(telegramProblems, fmt.Errorf("line %d: notify.telegram needs both bot_token and chat_id", line))
	}
	return notify, append(problems, telegramProblems...)
}

// readNotifyValue is readText for a value that must match format. want says what
// a right value looks like. A secret has an example placeholder, others have "".
func readNotifyValue(env environment, node *yaml.Node, name string, format *regexp.Regexp, want, example string, value *string) error {
	var text string
	if err := readText(env, node, name, &text); err != nil {
		return err
	}
	if text == "" {
		return nil
	}

	written := node
	if node.Kind == yaml.AliasNode {
		written = node.Alias
	}
	// A secret typed into the compose file is easily committed to git.
	if example != "" && !strings.Contains(written.Value, "$") {
		return fmt.Errorf("line %d: %s is a secret, use a placeholder such as %s", node.Line, name, example)
	}
	// The value is not shown, as it may be a secret.
	if !format.MatchString(text) {
		return fmt.Errorf("line %d: %s must be %s", node.Line, name, want)
	}
	*value = text
	return nil
}
