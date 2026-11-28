package server

import (
	"errors"
	"net/http"
	"strings"

	"github.com/hajimi11451/Linshu-Ops/internal/store"
	"golang.org/x/crypto/bcrypt"
)

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Email    string `json:"email"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	req.Username = strings.TrimSpace(req.Username)
	if len(req.Username) < 2 || len(req.Username) > 50 {
		writeCodeErr(w, http.StatusBadRequest, "用户名长度需在 2-50 位之间")
		return
	}
	if len(req.Password) < 6 {
		writeCodeErr(w, http.StatusBadRequest, "密码长度至少 6 位")
		return
	}

	if _, err := s.store.GetUserByUsername(req.Username); err == nil {
		writeCodeErr(w, http.StatusConflict, "用户名已存在")
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, "密码加密失败")
		return
	}
	u := &store.User{
		Username:     req.Username,
		Email:        strings.TrimSpace(req.Email),
		QQTarget:     s.cfg.OneBotTargetQQ,
		PasswordHash: string(hash),
	}
	if err := s.store.CreateUser(u); err != nil {
		writeCodeErr(w, http.StatusConflict, "用户名已存在或注册失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"code": 200,
		"msg":  "注册成功",
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeCodeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	u, err := s.store.GetUserByUsername(strings.TrimSpace(req.Username))
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeCodeErr(w, http.StatusUnauthorized, "用户名或密码错误")
			return
		}
		writeCodeErr(w, http.StatusInternalServerError, "系统错误")
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(req.Password)); err != nil {
		writeCodeErr(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}

	token, err := s.jwt.Generate(u.ID, u.Username)
	if err != nil {
		writeCodeErr(w, http.StatusInternalServerError, "生成登录令牌失败")
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     s.cfg.JWTCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(s.cfg.JWTTTL.Seconds()),
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"code":     200,
		"msg":      "登录成功",
		"username": u.Username,
		"user":     u,
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     s.cfg.JWTCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"code": 200,
		"msg":  "登出成功",
	})
}

func (s *Server) handleCurrentUser(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	u, err := s.store.GetUserByID(au.UserID)
	if err != nil {
		writeCodeErr(w, http.StatusNotFound, "用户不存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"code": 200,
		"user": u,
	})
}
