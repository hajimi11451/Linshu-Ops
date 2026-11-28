package server

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

func (s *Server) handleGetAlertContact(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	u, err := s.store.GetUserByID(au.UserID)
	if err != nil {
		writeCodeErr(w, http.StatusNotFound, "用户不存在")
		return
	}
	qq := u.QQTarget
	if qq == "" {
		qq = s.cfg.OneBotTargetQQ
	}
	webhook := u.WebhookURL
	if webhook == "" {
		webhook = s.cfg.AlertWebhookURL
	}
	writeOK(w, map[string]any{
		"email":            u.Email,
		"qqTarget":         qq,
		"webhookUrl":       webhook,
		"mailConfigured":   s.notifier.MailConfigured(),
		"oneBotConfigured": s.notifier.OneBotConfigured(),
	}, "")
}

func (s *Server) handleSaveAlertContact(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	u, err := s.store.GetUserByID(au.UserID)
	if err != nil {
		writeCodeErr(w, http.StatusNotFound, "用户不存在")
		return
	}

	var req struct {
		Email      *string `json:"email"`
		QQTarget   *string `json:"qqTarget"`
		WebhookURL *string `json:"webhookUrl"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}

	email := u.Email
	qq := u.QQTarget
	webhook := u.WebhookURL
	if req.Email != nil {
		email = strings.TrimSpace(*req.Email)
	}
	if req.QQTarget != nil {
		qq = strings.TrimSpace(*req.QQTarget)
	}
	if req.WebhookURL != nil {
		webhook = strings.TrimSpace(*req.WebhookURL)
	}

	if err := s.store.UpdateUserAlertChannels(au.UserID, email, qq, webhook); err != nil {
		writeCodeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	msg := "告警通知配置已保存"
	if email == "" && qq == "" && webhook == "" {
		msg = "告警通知配置已清空"
	}
	writeOK(w, map[string]any{
		"email":            email,
		"qqTarget":         qq,
		"webhookUrl":       webhook,
		"mailConfigured":   s.notifier.MailConfigured(),
		"oneBotConfigured": s.notifier.OneBotConfigured(),
	}, msg)
}

func (s *Server) handleSendAlertTest(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	u, _ := s.store.GetUserByID(au.UserID)

	var req struct {
		Channel    string `json:"channel"` // "email" | "qq" | "webhook" | "" (auto)
		Email      string `json:"email"`
		QQTarget   string `json:"qqTarget"`
		WebhookURL string `json:"webhookUrl"`
	}
	_ = decodeJSON(r, &req)

	email := strings.TrimSpace(req.Email)
	qq := strings.TrimSpace(req.QQTarget)
	webhook := strings.TrimSpace(req.WebhookURL)
	if u != nil {
		if email == "" {
			email = u.Email
		}
		if qq == "" {
			qq = u.QQTarget
		}
		if webhook == "" {
			webhook = u.WebhookURL
		}
	}
	if qq == "" {
		qq = s.cfg.OneBotTargetQQ
	}
	if webhook == "" {
		webhook = s.cfg.AlertWebhookURL
	}

	nowStr := time.Now().Format("2006-01-02 15:04:05")
	title := "[Linshu-Ops v2] 告警通知测试"
	body := fmt.Sprintf("这是一条来自 Linshu-Ops v2 的测试告警通知。\n用户：%s\n时间：%s\n通知链路运行正常。", au.Username, nowStr)

	channel := strings.ToLower(strings.TrimSpace(req.Channel))
	switch channel {
	case "qq":
		if qq == "" {
			writeCodeErr(w, http.StatusBadRequest, "请先填写目标 QQ 号")
			return
		}
		if err := s.notifier.SendQQ(r.Context(), qq, title+"\n\n"+body); err != nil {
			writeCodeErr(w, http.StatusBadRequest, "QQ 测试推送失败: "+err.Error())
			return
		}
		writeOK(w, map[string]any{"qqTarget": qq}, "QQ 测试通知已发送")
		return

	case "webhook":
		if webhook == "" {
			writeCodeErr(w, http.StatusBadRequest, "请先填写 Webhook 地址")
			return
		}
		if err := s.notifier.SendWebhook(r.Context(), webhook, title, body, "localhost", "测试通知", "无"); err != nil {
			writeCodeErr(w, http.StatusBadRequest, "Webhook 测试失败: "+err.Error())
			return
		}
		writeOK(w, map[string]any{"webhookUrl": webhook}, "Webhook 测试通知已发送")
		return

	default:
		if email == "" {
			writeCodeErr(w, http.StatusBadRequest, "请先保存紧急联系人邮箱，或在请求中传入 email")
			return
		}
		if err := s.notifier.SendEmail(email, title, body); err != nil {
			writeCodeErr(w, http.StatusBadRequest, err.Error())
			return
		}
		writeOK(w, map[string]any{"email": email}, "测试邮件已发送")
	}
}
