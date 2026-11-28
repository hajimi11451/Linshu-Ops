#!/usr/bin/env python3
"""
linshu-ctl — Zero-dependency CLI wrapper for Linshu-Ops v2 external read-only MCP (/mcp).
Automatically bypasses HTTP(S)_PROXY for loopback/LAN requests so proxy quota is never consumed.
"""
import argparse
import json
import os
import sys
import urllib.error
import urllib.request


def load_env_file(path: str) -> dict:
    data = {}
    if not os.path.isfile(path):
        return data
    try:
        with open(path, "r", encoding="utf-8") as f:
            for line in f:
                line = line.strip()
                if not line or line.startswith("#") or "=" not in line:
                    continue
                k, v = line.split("=", 1)
                data[k.strip()] = v.strip().strip('"').strip("'")
    except OSError:
        pass
    return data


def resolve_endpoint():
    env_file = os.environ.get("LINSHU_ENV_FILE", "/mnt/storage/workspace/linshu-ops/.env")
    file_env = load_env_file(env_file)
    url = os.environ.get("LINSHU_MCP_URL", "").strip()
    if not url:
        port = file_env.get("SERVER_PORT", "9003")
        url = f"http://127.0.0.1:{port}/mcp"
    token = os.environ.get("LINSHU_MCP_TOKEN", "").strip() or file_env.get("EXTERNAL_MCP_TOKEN", "").strip()
    return url, token


def call_mcp(tool_name: str, arguments: dict):
    url, token = resolve_endpoint()
    if not token:
        print("错误：未找到 EXTERNAL_MCP_TOKEN（请设置 LINSHU_MCP_TOKEN 或检查 /mnt/storage/workspace/linshu-ops/.env）", file=sys.stderr)
        sys.exit(1)

    payload = json.dumps({
        "jsonrpc": "2.0",
        "id": 1,
        "method": "tools/call",
        "params": {
            "name": tool_name,
            "arguments": arguments or {},
        },
    }).encode("utf-8")

    # Explicitly disable proxies when talking to local/LAN Linshu-Ops
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    req = urllib.request.Request(
        url,
        data=payload,
        method="POST",
        headers={
            "Content-Type": "application/json",
            "Authorization": f"Bearer {token}",
        },
    )
    try:
        with opener.open(req, timeout=90) as resp:
            body = json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as e:
        print(f"HTTP {e.code}: {e.read().decode('utf-8', errors='replace')}", file=sys.stderr)
        sys.exit(1)
    except Exception as e:
        print(f"请求 Linshu-Ops MCP 失败: {e}", file=sys.stderr)
        sys.exit(1)

    res = body.get("result") or {}
    contents = res.get("content") or []
    text = contents[0].get("text", "") if contents else ""
    if res.get("isError"):
        print(text or "工具调用返回错误", file=sys.stderr)
        sys.exit(2)
    try:
        return json.loads(text)
    except Exception:
        return text


def fmt_pct(v):
    return "-" if v is None else f"{v}%"


def print_overview(data: dict):
    servers = data.get("servers") or []
    print(f"Linshu-Ops 监控概览（用户: {data.get('user', '-')}，共 {len(servers)} 台服务器）")
    for s in servers:
        status = "监控中" if s.get("monitorEnabled") else "已暂停"
        temp = f" | 温度 {s['cpuTemp']}" if s.get("cpuTemp") else ""
        disk = f" | 磁盘 {s['diskUsage']}" if s.get("diskUsage") else ""
        load = f" | 负载 {s['loadAvg']}" if s.get("loadAvg") else ""
        alias = (s.get("serverAlias") or "").strip()
        ip = s.get("serverIp") or "-"
        label = f"{alias} ({ip})" if alias else ip
        print(
            f"· {label} [{status}] 健康 {s.get('healthScore', 0)}分({s.get('healthLabel', '-')})"
            f" | CPU {fmt_pct(s.get('cpuUsage'))} | 内存 {fmt_pct(s.get('memUsage'))}"
            f" ({s.get('availableMemory') or '-'}/{s.get('totalMemory') or '-'})"
            f"{load}{disk}{temp} | 告警 高:{s.get('highRiskCount', 0)}/活跃:{s.get('activeAlertCount', 0)}"
            f" | 日志项:{s.get('logConfigsCount', 0)} | 笔记:{s.get('notesCount', 0)}"
        )
    oc = data.get("opencode") or {}
    if oc:
        oc_state = f"运行中 {oc.get('rssMb', 0)}MB" if oc.get("running") else "待机 0MB"
        print(f"OpenCode 按需引擎: {oc_state}")


def main():
    parser = argparse.ArgumentParser(prog="linshu-ctl", description="Linshu-Ops v2 只读巡检与日志查询 CLI")
    parser.add_argument("--json", action="store_true", help="输出原始 JSON")
    sub = parser.add_subparsers(dest="cmd", required=True)

    sub.add_parser("overview", help="查看全部服务器健康概览")

    p_m = sub.add_parser("metrics", help="查看单台服务器详细指标与历史摘要")
    p_m.add_argument("server_ip")
    p_m.add_argument("time_range", nargs="?", default="1h")

    p_a = sub.add_parser("alerts", help="查看近期告警记录")
    p_a.add_argument("--server", dest="server_ip", default="")
    p_a.add_argument("--level", dest="risk_level", default="")
    p_a.add_argument("-n", "--limit", type=int, default=15)

    p_c = sub.add_parser("configs", help="查看已配置的项目/Docker/systemd 日志监控项")
    p_c.add_argument("--server", dest="server_ip", default="")

    p_l = sub.add_parser("logs", help="拉取指定服务器的项目/容器/服务日志")
    p_l.add_argument("server_ip")
    p_l.add_argument("target", help="已配置组件名，或文件路径 / docker:容器名 / systemd:服务名")
    p_l.add_argument("-n", "--lines", type=int, default=120)
    p_l.add_argument("--grep", dest="keyword", default="")
    p_l.add_argument("--sudo", action="store_true")

    p_d = sub.add_parser("diagnose", help="拉取日志并调用 DeepSeek 4.1 根因诊断")
    p_d.add_argument("server_ip")
    p_d.add_argument("target", help="已配置组件名，或文件路径 / docker:容器名 / systemd:服务名")
    p_d.add_argument("-n", "--lines", type=int, default=150)
    p_d.add_argument("--sudo", action="store_true")

    p_n = sub.add_parser("notes", help="查看指定服务器隔离目录 notes/ 中的排障笔记")
    p_n.add_argument("server_ip")
    p_n.add_argument("filename", nargs="?", default="")

    args = parser.parse_args()

    if args.cmd == "overview":
        res = call_mcp("linshu_overview", {})
        if args.json or not isinstance(res, dict):
            print(json.dumps(res, ensure_ascii=False, indent=2))
        else:
            print_overview(res)
    elif args.cmd == "metrics":
        res = call_mcp("linshu_server_metrics", {"server_ip": args.server_ip, "time_range": args.time_range})
        print(json.dumps(res, ensure_ascii=False, indent=2))
    elif args.cmd == "alerts":
        res = call_mcp("linshu_list_alerts", {"server_ip": args.server_ip, "risk_level": args.risk_level, "limit": args.limit})
        print(json.dumps(res, ensure_ascii=False, indent=2))
    elif args.cmd == "configs":
        res = call_mcp("linshu_list_log_configs", {"server_ip": args.server_ip})
        print(json.dumps(res, ensure_ascii=False, indent=2))
    elif args.cmd in ("logs", "diagnose"):
        is_path = args.target.startswith("/") or args.target.startswith("docker:") or args.target.startswith("systemd:")
        params = {"server_ip": args.server_ip, "lines": args.lines, "use_sudo": args.sudo}
        if is_path:
            params["log_path"] = args.target
        else:
            params["component"] = args.target
        if args.cmd == "logs":
            params["keyword"] = args.keyword
            res = call_mcp("linshu_read_project_log", params)
            if not args.json and isinstance(res, dict) and "content" in res:
                print(res["content"])
            else:
                print(json.dumps(res, ensure_ascii=False, indent=2))
        else:
            res = call_mcp("linshu_diagnose_log", params)
            print(json.dumps(res, ensure_ascii=False, indent=2))
    elif args.cmd == "notes":
        res = call_mcp("linshu_server_notes", {"server_ip": args.server_ip, "filename": args.filename})
        if not args.json and isinstance(res, dict) and "content" in res:
            print(res["content"])
        else:
            print(json.dumps(res, ensure_ascii=False, indent=2))


if __name__ == "__main__":
    main()
