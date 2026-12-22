// Package notify sends daily match notifications and records sent matches.
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/exiguus/fedimatch/internal/config"
	"github.com/exiguus/fedimatch/internal/matching"
	"github.com/exiguus/fedimatch/internal/model"
	"github.com/exiguus/fedimatch/internal/storage"
)

const (
	defaultAPIBase     = "https://api.telegram.org"
	requestTimeout     = 10 * time.Second
	maxResponseBytes   = 64 * 1024
	maxAlertRunes      = 4000
	matchDateLayout    = "2006-01-02"
	contentTypeJSON    = "application/json"
	parseModeHTML      = "HTML"
	telegramBotPath    = "/bot"
	telegramSendPath   = "/sendMessage"
	localUsersPath     = "/users/"
	localProfileSuffix = ".html"
)

// Sender sends the best unsent match through the Telegram Bot API.
type Sender struct {
	cfg     config.Config
	store   *storage.Store
	logger  *slog.Logger
	apiBase string
	now     func() time.Time
	client  *http.Client
}

// sendMessageRequest is the JSON body accepted by Telegram sendMessage.
type sendMessageRequest struct {
	ChatID                string `json:"chat_id"`
	Text                  string `json:"text"`
	ParseMode             string `json:"parse_mode"`
	DisableWebPagePreview bool   `json:"disable_web_page_preview"`
}

// telegramResponse is the subset of the Telegram response used by Sender.
type telegramResponse struct {
	OK          bool   `json:"ok"`
	Description string `json:"description"`
}

// NewSender returns a Sender using the public Telegram API and current time.
func NewSender(cfg config.Config, store *storage.Store, logger *slog.Logger) *Sender {
	return NewSenderWithAPI(cfg, store, logger, defaultAPIBase, time.Now)
}

// NewSenderWithAPI returns a Sender with a custom API base URL and clock.
func NewSenderWithAPI(
	cfg config.Config,
	store *storage.Store,
	logger *slog.Logger,
	apiBase string,
	now func() time.Time,
) *Sender {
	if apiBase == "" {
		apiBase = defaultAPIBase
	}
	if now == nil {
		now = time.Now
	}
	return &Sender{
		cfg:     cfg,
		store:   store,
		logger:  logger,
		apiBase: strings.TrimRight(apiBase, "/"),
		now:     now,
		client: &http.Client{
			Transport:     nil,
			CheckRedirect: nil,
			Jar:           nil,
			Timeout:       requestTimeout,
		},
	}
}

// SendDaily sends the best unsent match when it meets the configured threshold.
func (s *Sender) SendDaily(ctx context.Context, scorer *matching.Scorer) (bool, error) {
	results, err := scorer.ScoreAll()
	if err != nil {
		return false, fmt.Errorf("score candidates: %w", err)
	}
	next, found, err := scorer.NextUnsent(results)
	if err != nil {
		return false, fmt.Errorf("find next unsent match: %w", err)
	}
	if !found {
		if s.logger != nil {
			s.logger.InfoContext(ctx, "no unsent match")
		}
		return false, nil
	}
	if next.Score < s.cfg.Match.MinScore {
		if s.logger != nil {
			s.logger.InfoContext(
				ctx,
				"match score below minimum",
				"score",
				next.Score,
				"min_score",
				s.cfg.Match.MinScore,
			)
		}
		return false, nil
	}
	if s.cfg.Telegram.Token == "" || s.cfg.Telegram.ChatID == "" {
		return false, errors.New("telegram not configured")
	}
	if serr := s.sendMessage(ctx, next); serr != nil {
		return false, fmt.Errorf("send telegram message: %w", serr)
	}
	if serr := s.recordMatch(next); serr != nil {
		return false, fmt.Errorf("record sent match: %w", serr)
	}
	if s.logger != nil {
		s.logger.InfoContext(ctx, "daily match sent", "acct", next.User.Acct)
	}
	return true, nil
}

func (s *Sender) sendMessage(ctx context.Context, result matching.Result) error {
	return s.postText(ctx, buildMessage(s.cfg.Web.BaseURL, result), parseModeHTML, false)
}

// SendAlert sends a plain-text failure alert about a failed command to the
// owner. The message is truncated to the Telegram length limit.
func (s *Sender) SendAlert(ctx context.Context, command string, runErr error) error {
	if s.cfg.Telegram.Token == "" || s.cfg.Telegram.ChatID == "" {
		return errors.New("telegram not configured")
	}
	return s.postText(ctx, alertText(command, runErr), "", true)
}

// alertText builds the failure alert message, truncated rune-safely to the
// Telegram message length limit.
func alertText(command string, runErr error) string {
	text := "fedimatch " + command + " failed:\n" + runErr.Error()
	runes := []rune(text)
	if len(runes) > maxAlertRunes {
		text = string(runes[:maxAlertRunes])
	}
	return text
}

// postText delivers one Telegram sendMessage call with the given text, parse
// mode and link-preview setting.
func (s *Sender) postText(ctx context.Context, text, parseMode string, disablePreview bool) error {
	requestBody := sendMessageRequest{
		ChatID:                s.cfg.Telegram.ChatID,
		Text:                  text,
		ParseMode:             parseMode,
		DisableWebPagePreview: disablePreview,
	}
	payload, err := json.Marshal(requestBody)
	if err != nil {
		return fmt.Errorf("marshal telegram request: %w", err)
	}
	response, err := s.postMessage(ctx, payload)
	if err != nil {
		return fmt.Errorf("post telegram message: %w", err)
	}
	if !response.OK {
		return fmt.Errorf("telegram API error: %s", response.Description)
	}
	return nil
}

func (s *Sender) postMessage(ctx context.Context, payload []byte) (telegramResponse, error) {
	endpoint := s.apiBase + telegramBotPath + s.cfg.Telegram.Token + telegramSendPath
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return emptyTelegramResponse(), fmt.Errorf("build telegram request: %w", err)
	}
	request.Header.Set("Content-Type", contentTypeJSON)
	response, err := s.client.Do(request)
	if err != nil {
		return emptyTelegramResponse(), fmt.Errorf("send telegram request: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	decoded, derr := decodeTelegramResponse(response.Body)
	if derr != nil {
		return emptyTelegramResponse(), derr
	}
	return decoded, nil
}

func decodeTelegramResponse(body io.Reader) (telegramResponse, error) {
	payload, err := io.ReadAll(io.LimitReader(body, maxResponseBytes))
	if err != nil {
		return emptyTelegramResponse(), fmt.Errorf("read telegram response: %w", err)
	}
	decoded := telegramResponse{OK: false, Description: ""}
	if derr := json.Unmarshal(payload, &decoded); derr != nil {
		return emptyTelegramResponse(), fmt.Errorf("decode telegram response: %w", derr)
	}
	return decoded, nil
}

func emptyTelegramResponse() telegramResponse {
	return telegramResponse{OK: false, Description: ""}
}

func buildMessage(baseURL string, result matching.Result) string {
	user := result.User
	profileURL := baseURL + localUsersPath + storage.SanitizeName(user.Acct) + localProfileSuffix
	return fmt.Sprintf("<b>fedimatch daily match</b>\n%s (%s)\nScore: %.3f\nReasons: %s\nProfile: %s",
		html.EscapeString(user.DisplayName), html.EscapeString(user.Acct), result.Score,
		html.EscapeString(strings.Join(result.Reasons, ", ")), profileURL)
}

func (s *Sender) recordMatch(result matching.Result) error {
	match := &model.Match{
		Type:    model.TypeMatch,
		Date:    s.now().UTC().Format(matchDateLayout),
		Acct:    result.User.Acct,
		Score:   result.Score,
		Sent:    true,
		Reasons: result.Reasons,
	}
	if err := s.store.SaveMatch(match); err != nil {
		return fmt.Errorf("save match history: %w", err)
	}
	return nil
}
