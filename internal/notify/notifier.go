package notify

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/smtp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hajimi11451/Linshu-Ops/internal/config"
	"github.com/hajimi11451/Linshu-Ops/internal/store"
)

// Notifier sends high-risk alerts over Email (SMTP), QQ (OneBot v11 HTTP), and generic Webhook.
type Notifier struct {
	cfg        *config.Config
	store      *store.Store
	httpClient *http.Client
	mu         sync.Mutex
	cooldowns  map[string]time.Time
}

func NewNotifier(cfg *config.Config, st *store.Store) *Notifier {
	return &Notifier{
		cfg:        cfg,
		store:      st,
		httpClient: &http.Client{Timeout: 12 * time.Second},
		cooldowns:  make(map[string]time.Time),
	}
}

// Start runs the periodic high-risk alert checker with cooldown deduplication.
func (n *Notifier) Start(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(n.cfg.AlertCheckInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				n.checkAndNotify(ctx)
			}
		}
	}()
}

func (n *Notifier) checkAndNotify(ctx context.Context) {
	since := time.Now().Add(-15 * time.Minute)
	alerts, err := n.store.ListRecentHighRiskInfos(since)
	if err != nil || len(alerts) == 0 {
		return
	}

	userCache := map[int64]*store.User{}
	for _, a := range alerts {
		key := fmt.Sprintf("%d|%s|%s", a.UserID, a.ServerIP, a.Component)
		if !n.allowSend(key) {
			continue
		}
		u, ok := userCache[a.UserID]
		if !ok {
			u, _ = n.store.GetUserByID(a.UserID)
			userCache[a.UserID] = u
		}
		serverLabel := store.FormatServerLabel(a.ServerIP, n.store.GetServerAlias(a.UserID, a.ServerIP))
		title := fmt.Sprintf("[Linshu-Ops 高危告警] %s · %s", serverLabel, a.Component)
		body := fmt.Sprintf(
			"服务器: %s\n组件: %s\n风险等级: %s\n时间: %s\n摘要: %s\n根因分析: %s",
			serverLabel, a.Component, a.RiskLevel,
			a.CreatedAt.Format("2006-01-02 15:04:05"),
			a.ErrorSummary, a.AnalysisResult,
		)

		sentAny := false
		email := ""
		qq := n.cfg.OneBotTargetQQ
		webhook := n.cfg.AlertWebhookURL
		if u != nil {
			email = u.Email
			if strings.TrimSpace(u.QQTarget) != "" {
				qq = u.QQTarget
			}
			if strings.TrimSpace(u.WebhookURL) != "" {
				webhook = u.WebhookURL
			}
		}

		if qq != "" && n.cfg.OneBotAPIURL != "" {
			if err := n.SendQQ(ctx, qq, title+"\n\n"+body); err != nil {
				slog.Warn("qq alert send failed", "err", err)
			} else {
				sentAny = true
			}
		}
		if webhook != "" {
			if err := n.SendWebhook(ctx, webhook, title, body, a.ServerIP, a.Component, a.RiskLevel); err != nil {
				slog.Warn("webhook alert send failed", "err", err)
			} else {
				sentAny = true
			}
		}
		if email != "" && n.MailConfigured() {
			if err := n.SendEmail(email, title, body); err != nil {
				slog.Warn("email alert send failed", "err", err)
			} else {
				sentAny = true
			}
		}
		if sentAny {
			n.markSent(key)
		}
	}
}

func (n *Notifier) allowSend(key string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	last, ok := n.cooldowns[key]
	if !ok {
		return true
	}
	return time.Since(last) >= n.cfg.AlertCooldown
}

func (n *Notifier) markSent(key string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.cooldowns[key] = time.Now()
}

func (n *Notifier) MailConfigured() bool {
	return strings.TrimSpace(n.cfg.MailHost) != "" &&
		strings.TrimSpace(n.cfg.MailUsername) != "" &&
		strings.TrimSpace(n.cfg.MailPassword) != ""
}

func (n *Notifier) OneBotConfigured() bool {
	return strings.TrimSpace(n.cfg.OneBotAPIURL) != ""
}

// SendQQ sends a private message via OneBot v11 HTTP API (e.g. SnowLuma / NapCat).
func (n *Notifier) SendQQ(ctx context.Context, targetQQ, text string) error {
	if !n.OneBotConfigured() {
		return errors.New("未配置 ONEBOT_API_URL，无法发送 QQ 通知")
	}
	uid, err := strconv.ParseInt(strings.TrimSpace(targetQQ), 10, 64)
	if err != nil || uid <= 0 {
		return fmt.Errorf("无效的 QQ 号: %s", targetQQ)
	}
	payload, _ := json.Marshal(map[string]any{
		"user_id": uid,
		"message": text,
	})
	url := n.cfg.OneBotAPIURL + "/send_private_msg"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if n.cfg.OneBotAccessToken != "" {
		req.Header.Set("Authorization", "Bearer "+n.cfg.OneBotAccessToken)
	}
	resp, err := n.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("OneBot HTTP %d: %s", resp.StatusCode, string(body))
	}
	return nil
}

// SendWebhook posts a JSON alert payload to a custom webhook URL.
func (n *Notifier) SendWebhook(ctx context.Context, webhookURL, title, content, serverIP, component, level string) error {
	payload, _ := json.Marshal(map[string]any{
		"title":     title,
		"content":   content,
		"serverIp":  serverIP,
		"component": component,
		"riskLevel": level,
		"timestamp": time.Now().Format(time.RFC3339),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := n.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("Webhook HTTP %d", resp.StatusCode)
	}
	return nil
}

// SendEmail sends a UTF-8 plain text email via SMTP (implicit TLS on 465 or STARTTLS on 587).
func (n *Notifier) SendEmail(to, subject, body string) error {
	if !n.MailConfigured() {
		return errors.New("未配置 SMTP 邮件发件账号（MAIL_USERNAME / MAIL_PASSWORD）")
	}
	addr := net.JoinHostPort(n.cfg.MailHost, strconv.Itoa(n.cfg.MailPort))
	from := n.cfg.MailFrom
	if from == "" {
		from = n.cfg.MailUsername
	}
	msg := fmt.Sprintf("From: %s\r\nTo: %s\r\nSubject: %s\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n%s",
		from, to, subject, body)

	auth := smtp.PlainAuth("", n.cfg.MailUsername, n.cfg.MailPassword, n.cfg.MailHost)

	if n.cfg.MailPort == 465 {
		tlsCfg := &tls.Config{ServerName: n.cfg.MailHost}
		conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 8 * time.Second}, "tcp", addr, tlsCfg)
		if err != nil {
			return fmt.Errorf("SMTP TLS 连接失败: %w", err)
		}
		c, err := smtp.NewClient(conn, n.cfg.MailHost)
		if err != nil {
			return err
		}
		defer c.Close()
		if err := c.Auth(auth); err != nil {
			return fmt.Errorf("SMTP 认证失败: %w", err)
		}
		if err := c.Mail(from); err != nil {
			return err
		}
		if err := c.Rcpt(to); err != nil {
			return err
		}
		w, err := c.Data()
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(msg)); err != nil {
			return err
		}
		if err := w.Close(); err != nil {
			return err
		}
		return c.Quit()
	}

	return smtp.SendMail(addr, auth, from, []string{to}, []byte(msg))
}
