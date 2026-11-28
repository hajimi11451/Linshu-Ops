package server

import (
	"net/http"
	"strings"

	"github.com/hajimi11451/Linshu-Ops/internal/monitor"
	"github.com/hajimi11451/Linshu-Ops/internal/sshclient"
)

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	au := authUserFromCtx(r.Context())
	servers, enabledMap := s.monitor.GetMonitoredIPs(au.UserID)

	targetIP := sshclient.NormalizeServerIP(strings.TrimSpace(r.URL.Query().Get("ip")))
	if targetIP == "" && len(servers) > 0 {
		targetIP = servers[0]
	}

	found := false
	for _, srv := range servers {
		if srv == targetIP {
			found = true
			break
		}
	}
	if !found {
		targetIP = ""
	}

	aliases, _ := s.store.ListServerAliases(au.UserID)
	if aliases == nil {
		aliases = map[string]string{}
	}

	dashboard := map[string]any{
		"servers":       servers,
		"serverAliases": aliases,
		"selectedIp":    nil,
		"selectedAlias": "",
	}
	if targetIP != "" {
		history := s.monitor.GetHistory(targetIP)
		current := s.monitor.GetRealtime(targetIP)
		dashboard["selectedIp"] = targetIP
		dashboard["selectedAlias"] = aliases[targetIP]
		dashboard["history"] = history
		dashboard["current"] = current
		dashboard["monitorEnabled"] = enabledMap[targetIP]
		dashboard["healthState"] = monitor.BuildHealthState(s.store, au.UserID, targetIP, current, history)
	} else {
		dashboard["history"] = []monitor.MetricPoint{}
		dashboard["current"] = map[string]any{}
		dashboard["monitorEnabled"] = false
		dashboard["healthState"] = map[string]any{}
	}

	writeJSON(w, http.StatusOK, dashboard)
}
