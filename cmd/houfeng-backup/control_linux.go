package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

const managementPath = "/api/settings/backups"

type peerKey struct{}

// Processor and deletion worker share the UID and fence mount. Require the
// actual running Center's init PID as seen from the host, not just its UID.
func (m *manager) peer(ctx context.Context, c net.Conn) context.Context {
	conn, ok := c.(*net.UnixConn)
	if !ok {
		return ctx
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return ctx
	}
	var cred *unix.Ucred
	if raw.Control(func(fd uintptr) { cred, _ = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED) }) != nil || cred == nil || cred.Uid != 10001 {
		return ctx
	}
	return context.WithValue(ctx, peerKey{}, cred.Pid)
}
func (m *manager) authorized(w http.ResponseWriter, r *http.Request) {
	pid, ok := r.Context().Value(peerKey{}).(int32)
	if ok && pid > 1 {
		ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
		defer cancel()
		if id, err := m.container(ctx, "houfeng"); err == nil {
			live, err := dockerOutput(ctx, "inspect", "--format", "{{.State.Pid}}", id)
			if err == nil && strconv.Itoa(int(pid)) == live {
				m.handle(w, r)
				return
			}
		}
	}
	apiError(w, 403, "仅允许当前候风服务访问")
}
func apiError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

type managementStatus struct {
	Policy   policy    `json:"policy"`
	Running  bool      `json:"running"`
	Pending  bool      `json:"pending"`
	Next     string    `json:"next_at"`
	Error    string    `json:"error"`
	Archives []archive `json:"archives"`
}

func (m *manager) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == http.MethodGet && r.URL.Path != managementPath {
		m.download(w, r)
		return
	}
	var changed policy
	status := http.StatusOK
	switch {
	case r.URL.Path == managementPath && r.Method == http.MethodGet:
	case r.URL.Path == managementPath && r.Method == http.MethodPut:
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		d.DisallowUnknownFields()
		var input struct {
			Enabled *bool  `json:"enabled"`
			Time    string `json:"time"`
			Keep    int    `json:"keep"`
		}
		if d.Decode(&input) != nil || d.Decode(new(any)) != io.EOF || input.Enabled == nil {
			apiError(w, 400, "备份策略不完整")
			return
		}
		changed = policy{*input.Enabled, input.Time, input.Keep}
		if !changed.valid() {
			apiError(w, 400, "请检查备份时间和保留份数")
			return
		}
	case r.URL.Path == managementPath+"/run" && r.Method == http.MethodPost:
		status = http.StatusAccepted
	default:
		apiError(w, 404, "未知备份操作")
		return
	}
	m.mu.Lock()
	s := m.state
	if r.Method != http.MethodGet {
		if m.running || (status == http.StatusAccepted && s.Manual && s.Error == "") {
			m.mu.Unlock()
			apiError(w, 409, "已有备份任务正在处理")
			return
		}
		if status == http.StatusAccepted {
			s.Manual = true
			s.RetryAt = time.Time{}
		} else {
			s.Policy = changed
		}
		if err := m.save(s); err != nil {
			m.mu.Unlock()
			apiError(w, 503, "无法保存备份任务")
			return
		}
		if r.Method == http.MethodPut && m.markEnabled(s.Policy.Enabled) != nil {
			m.mu.Unlock()
			apiError(w, 503, "已保存策略，无法更新备份告警状态")
			return
		}
		m.notify()
	}
	next := s.next(time.Now())
	info := managementStatus{Policy: s.Policy, Running: m.running, Pending: s.Manual || s.Policy.Enabled && !s.PendingSince.IsZero(), Error: s.Error, Archives: s.Archives}
	if s.Manual {
		next = time.Now()
	}
	if !next.IsZero() {
		if s.RetryAt.After(next) {
			next = s.RetryAt
		}
		info.Next = next.Format(time.RFC3339)
	}
	m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(info)
}
func (m *manager) download(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	var selected archive
	for _, a := range m.state.Archives {
		if r.URL.Path == managementPath+"/"+a.ID+"/download" {
			selected = a
			break
		}
	}
	if selected.ID == "" {
		m.mu.Unlock()
		apiError(w, 404, "备份不存在或已轮换")
		return
	}
	f, err := os.OpenFile(filepath.Join(m.export, selected.ID), os.O_RDONLY|unix.O_NOFOLLOW, 0)
	m.mu.Unlock()
	if err != nil {
		apiError(w, 404, "备份文件不可用")
		return
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil || !stat.Mode().IsRegular() || stat.Size() != selected.Bytes {
		apiError(w, 503, "备份文件不完整")
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, selected.ID))
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, selected.ID, selected.Created, f)
}
func (m *manager) serve(parent context.Context) error {
	path := filepath.Join(m.project, "maintenance/backup/manage.sock")
	if i, err := os.Lstat(path); err == nil {
		if i.Mode()&os.ModeSocket == 0 {
			return errors.New("management socket path occupied")
		}
		if err = os.Remove(path); err != nil {
			return err
		}
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer l.Close()
	if err = os.Chown(path, 0, 10001); err != nil {
		return err
	}
	if err = os.Chmod(path, 0660); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	srv := http.Server{Handler: http.HandlerFunc(m.authorized), ConnContext: m.peer, ReadTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8192}
	done := make(chan error, 1)
	go func() { done <- srv.Serve(l); cancel() }()
	loopErr := m.loop(ctx)
	_ = srv.Close()
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return loopErr
}
