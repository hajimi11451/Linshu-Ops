package sshclient

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

const (
	DefaultConnectTimeout = 6 * time.Second
	DefaultCommandTimeout = 20 * time.Second
	MaxOutputBytes        = 256 * 1024
)

// Target describes how to authenticate to a remote Linux host via SSH.
type Target struct {
	Host       string // accepts "ip", "ip:port", "hostname:port", or "[ipv6]:port"
	Username   string
	Password   string
	PrivateKey string
}

// Result contains the stdout+stderr output and exit code of a remote command.
type Result struct {
	ExitCode int
	Stdout   string
	Stderr   string
	Output   string
}

// ParseHostPort normalizes "host", "host:port", or "[ipv6]:port" into a dialable address.
func ParseHostPort(raw string) (host string, port int, addr string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", 22, ""
	}
	if h, p, err := net.SplitHostPort(s); err == nil {
		if pn, err := strconv.Atoi(p); err == nil && pn > 0 && pn <= 65535 {
			return h, pn, net.JoinHostPort(h, strconv.Itoa(pn))
		}
		return h, 22, net.JoinHostPort(h, "22")
	}
	s = strings.Trim(s, "[]")
	return s, 22, net.JoinHostPort(s, "22")
}

// NormalizeServerIP preserves custom ports while stripping default ":22".
func NormalizeServerIP(raw string) string {
	host, port, _ := ParseHostPort(raw)
	if host == "" {
		return ""
	}
	if port == 22 {
		return host
	}
	if strings.Contains(host, ":") {
		return fmt.Sprintf("[%s]:%d", host, port)
	}
	return fmt.Sprintf("%s:%d", host, port)
}

func buildAuthMethods(t Target) ([]ssh.AuthMethod, error) {
	var methods []ssh.AuthMethod

	if pk := strings.TrimSpace(t.PrivateKey); pk != "" {
		var signer ssh.Signer
		var err error
		if t.Password != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase([]byte(pk), []byte(t.Password))
			if err != nil {
				signer, err = ssh.ParsePrivateKey([]byte(pk))
			}
		} else {
			signer, err = ssh.ParsePrivateKey([]byte(pk))
		}
		if err != nil {
			return nil, fmt.Errorf("parse ssh private key: %w", err)
		}
		methods = append(methods, ssh.PublicKeys(signer))
	}

	if t.Password != "" {
		pw := t.Password
		methods = append(methods,
			ssh.Password(pw),
			ssh.KeyboardInteractive(func(user, instruction string, questions []string, echos []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					answers[i] = pw
				}
				return answers, nil
			}),
		)
	}

	if len(methods) == 0 {
		return nil, errors.New("SSH 凭据不能为空（请提供密码或私钥）")
	}
	return methods, nil
}

// Dial opens an SSH client connection with context-aware timeout.
func Dial(ctx context.Context, t Target) (*ssh.Client, error) {
	_, _, addr := ParseHostPort(t.Host)
	if addr == "" {
		return nil, errors.New("服务器地址不能为空")
	}
	if strings.TrimSpace(t.Username) == "" {
		return nil, errors.New("SSH 用户名不能为空")
	}

	authMethods, err := buildAuthMethods(t)
	if err != nil {
		return nil, err
	}

	cfg := &ssh.ClientConfig{
		User:            strings.TrimSpace(t.Username),
		Auth:            authMethods,
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         DefaultConnectTimeout,
	}

	dialer := &net.Dialer{Timeout: DefaultConnectTimeout}
	conn, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("SSH 连接失败 (%s): %w", addr, err)
	}

	// Enforce handshake deadline
	deadline := time.Now().Add(DefaultConnectTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)

	sshConn, chans, reqs, err := ssh.NewClientConn(conn, addr, cfg)
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("SSH 认证失败 (%s@%s): %w", cfg.User, addr, err)
	}
	_ = conn.SetDeadline(time.Time{})
	return ssh.NewClient(sshConn, chans, reqs), nil
}

// TestConnection verifies TCP reachability and SSH authentication.
func TestConnection(ctx context.Context, t Target) error {
	ctx, cancel := context.WithTimeout(ctx, DefaultConnectTimeout+2*time.Second)
	defer cancel()
	client, err := Dial(ctx, t)
	if err != nil {
		return err
	}
	_ = client.Close()
	return nil
}

// Exec runs a single command on a fresh SSH session with bounded output and context cancellation.
func Exec(ctx context.Context, t Target, command string) (Result, error) {
	return ExecWithStdin(ctx, t, command, "")
}

// ExecSudo runs command with sudo -S, piping password via stdin (never exposing it on the command line).
func ExecSudo(ctx context.Context, t Target, command string) (Result, error) {
	if strings.TrimSpace(t.Username) == "root" {
		return Exec(ctx, t, command)
	}
	if t.Password == "" {
		return Exec(ctx, t, "sudo -n sh -c "+ShellQuote(command))
	}
	wrapped := "sudo -S -p '' sh -c " + ShellQuote(command)
	return ExecWithStdin(ctx, t, wrapped, t.Password+"\n")
}

// ExecWithStdin runs command with optional stdin payload.
func ExecWithStdin(ctx context.Context, t Target, command, stdinPayload string) (Result, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, DefaultCommandTimeout)
		defer cancel()
	}

	client, err := Dial(ctx, t)
	if err != nil {
		return Result{ExitCode: -1, Output: err.Error()}, err
	}
	defer client.Close()

	return RunOnClient(ctx, client, command, stdinPayload)
}

// RunOnClient executes a command on an existing SSH connection.
func RunOnClient(ctx context.Context, client *ssh.Client, command, stdinPayload string) (Result, error) {
	session, err := client.NewSession()
	if err != nil {
		return Result{ExitCode: -1}, fmt.Errorf("open ssh session: %w", err)
	}
	defer session.Close()

	if stdinPayload != "" {
		session.Stdin = strings.NewReader(stdinPayload)
	}

	stdoutBuf := &limitedBuffer{limit: MaxOutputBytes}
	stderrBuf := &limitedBuffer{limit: MaxOutputBytes / 2}
	session.Stdout = stdoutBuf
	session.Stderr = stderrBuf

	done := make(chan error, 1)
	go func() {
		done <- session.Run(command)
	}()

	var runErr error
	select {
	case <-ctx.Done():
		_ = session.Signal(ssh.SIGKILL)
		_ = session.Close()
		return Result{ExitCode: -1, Output: "SSH 命令已取消或超时"}, ctx.Err()
	case runErr = <-done:
	}

	exitCode := 0
	if runErr != nil {
		var exitErr *ssh.ExitError
		if errors.As(runErr, &exitErr) {
			exitCode = exitErr.ExitStatus()
		} else {
			exitCode = -1
		}
	}

	outStr := strings.TrimSpace(stdoutBuf.String())
	errStr := strings.TrimSpace(stderrBuf.String())
	merged := outStr
	if errStr != "" {
		if merged != "" {
			merged += "\n" + errStr
		} else {
			merged = errStr
		}
	}

	return Result{
		ExitCode: exitCode,
		Stdout:   outStr,
		Stderr:   errStr,
		Output:   merged,
	}, nil
}

// ShellQuote safely single-quotes a string for POSIX sh.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	remain := l.limit - l.buf.Len()
	if remain <= 0 {
		return origLen, nil
	}
	if len(p) > remain {
		p = p[:remain]
	}
	_, err := l.buf.Write(p)
	if err != nil && !errors.Is(err, io.ErrShortWrite) {
		return 0, err
	}
	return origLen, nil
}

func (l *limitedBuffer) String() string {
	return l.buf.String()
}
