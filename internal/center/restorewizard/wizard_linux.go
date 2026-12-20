//go:build linux

// Package restorewizard serves a temporary, loopback-only disaster recovery interface.
package restorewizard

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	"houfeng/internal/center/composerecovery"
	"houfeng/internal/center/recordbackup"
	"houfeng/internal/center/recoveryimages"
)

//go:embed index.html
var assets embed.FS

type status struct {
	Stage     string                             `json:"stage"`
	Message   string                             `json:"message"`
	Error     string                             `json:"error,omitempty"`
	Busy      bool                               `json:"busy"`
	Archives  []string                           `json:"archives"`
	Summary   *recordbackup.ComposeBundleSummary `json:"summary,omitempty"`
	FreeBytes uint64                             `json:"free_bytes,omitempty"`
}

type server struct {
	mu                                                                     sync.Mutex
	state                                                                  status
	target, projectName, archives, stage, archive, identity, token, origin string
	ctx                                                                    context.Context
	wg                                                                     sync.WaitGroup
	changed                                                                time.Time
	// compose starts the restored project and waits for container health.
	compose func(ctx context.Context, projectDirectory string) error
}

// Startup may be retried after a failure: a missing proxy network or delayed
// ClamAV readiness are ordinary fresh-host conditions the operator can correct.
var startStages = []string{"verified", "start_error"}

func composeUp(ctx context.Context, projectDirectory string) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/docker", "--host", "unix:///var/run/docker.sock", "compose", "up", "--detach", "--wait", "--wait-timeout", "600", "--no-build", "--pull", "never")
	cmd.Dir = projectDirectory
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LANG=C", "LC_ALL=C"}
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	return cmd.Run()
}

// Run listens on an ephemeral IPv4 loopback port until ctx is cancelled. The URL
// fragment contains a short-lived capability; it is never sent in HTTP requests.
func Run(ctx context.Context, projectDirectory, projectName, archiveDirectory string, output io.Writer) error {
	for _, p := range []string{projectDirectory, archiveDirectory} {
		if !filepath.IsAbs(p) || filepath.Clean(p) != p || p == "/" {
			return errors.New("wizard directories must be canonical absolute paths")
		}
	}
	if os.Geteuid() != 0 {
		return errors.New("restore wizard requires host root")
	}
	info, err := os.Stat(archiveDirectory)
	if err != nil || !info.IsDir() {
		return errors.New("archive directory is unavailable")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer listener.Close()
	var secret [32]byte
	if _, err = rand.Read(secret[:]); err != nil {
		return err
	}
	// Keep streamed archives on the destination filesystem, avoiding a potentially
	// memory-backed /tmp for large backups. The directory is private to root.
	work, err := os.MkdirTemp(filepath.Dir(projectDirectory), ".houfeng-restore-wizard-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	s := &server{target: projectDirectory, projectName: projectName, archives: archiveDirectory, stage: work, token: hex.EncodeToString(secret[:]), origin: "http://" + listener.Addr().String(), ctx: ctx, compose: composeUp, state: status{Stage: "select", Message: "选择备份并提供恢复私钥。"}}
	s.changed = time.Now()
	httpServer := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 6 * time.Hour, IdleTimeout: 2 * time.Minute}
	fmt.Fprintf(output, "恢复向导仅在本机开放。请在本机浏览器打开：%s/#%s\n该地址含访问口令，向导结束前可重复打开，请勿分享。无操作 30 分钟或启动成功约 1 分钟后向导自动结束；按 Ctrl+C 可提前结束。\n远程主机请在自己的电脑运行 ssh -N -L %d:%s <用户>@<主机>，再打开上面的同一地址。\n", s.origin, s.token, listener.Addr().(*net.TCPAddr).AddrPort().Port(), listener.Addr().String())
	done := make(chan error, 1)
	go func() { done <- httpServer.Serve(listener) }()
	check := time.NewTicker(15 * time.Second)
	defer check.Stop()
serve:
	for {
		select {
		case err = <-done:
			if errors.Is(err, http.ErrServerClosed) {
				err = nil
			}
			cancel()
			break serve
		case <-ctx.Done():
			break serve
		case now := <-check.C:
			if s.expire(now) {
				break serve
			}
		}
	}
	shutdown, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if httpServer.Shutdown(shutdown) != nil {
		_ = httpServer.Close()
	}
	s.wg.Wait()
	return err
}

// Passive browser polling must not keep a private restore session alive.
func (s *server) expire(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	limit := 30 * time.Minute
	if s.state.Stage == "started" {
		limit = time.Minute
	}
	if s.state.Busy || now.Sub(s.changed) < limit {
		return false
	}
	s.state.Stage = "expired"
	return true
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
	if r.Host != strings.TrimPrefix(s.origin, "http://") {
		http.Error(w, "invalid host", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/" && r.Method == http.MethodGet {
		b, _ := assets.ReadFile("index.html")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(b)
		return
	}
	origin := r.Header.Get("Origin")
	if (origin != s.origin && (r.Method != http.MethodGet || origin != "")) || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") || subtle.ConstantTimeCompare([]byte(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")), []byte(s.token)) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch {
	case r.URL.Path == "/api/status" && r.Method == http.MethodGet:
		s.status(w)
	case r.URL.Path == "/api/inspect" && r.Method == http.MethodPost:
		s.inspect(w, r)
	case r.URL.Path == "/api/restore" && r.Method == http.MethodPost:
		s.restore(w, r)
	case r.URL.Path == "/api/start" && r.Method == http.MethodPost:
		s.start(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *server) status(w http.ResponseWriter) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.state
	entries, err := os.ReadDir(s.archives)
	if err == nil {
		for _, e := range entries {
			if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".age") {
				state.Archives = append(state.Archives, e.Name())
			}
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(state)
}
func (s *server) set(stage, message, problem string, busy bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.state.Stage = stage
	s.changed = time.Now()
	s.state.Message = message
	s.state.Error = problem
	s.state.Busy = busy
}
func (s *server) reserve(allowed ...string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.state.Busy {
		return false
	}
	for _, a := range allowed {
		if s.state.Stage == a {
			s.state.Busy = true
			s.state.Error = ""
			return true
		}
	}
	return false
}
func fail(w http.ResponseWriter, code int, message string) { http.Error(w, message, code) }
func copyPart(dst string, part *multipart.Part, max int64) error {
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	var reader io.Reader = part
	if max > 0 {
		reader = io.LimitReader(part, max+1)
	}
	n, err := io.Copy(f, reader)
	if err == nil && max > 0 && n > max {
		err = errors.New("file too large")
	}
	if e := f.Close(); err == nil {
		err = e
	}
	return err
}
func (s *server) cleanInput() {
	_ = os.Remove(filepath.Join(s.stage, "identity"))
	_ = os.Remove(filepath.Join(s.stage, "archive.age"))
	s.archive = ""
	s.identity = ""
}
func (s *server) inspect(w http.ResponseWriter, r *http.Request) {
	if !s.reserve("select", "error") {
		fail(w, 409, "操作正在进行或当前步骤不可用")
		return
	}
	s.cleanInput()
	s.mu.Lock()
	s.state.Summary = nil
	s.state.FreeBytes = 0
	s.mu.Unlock()
	var space unix.Statfs_t
	if unix.Statfs(s.stage, &space) != nil || space.Bavail*uint64(space.Bsize) <= 64<<20 {
		s.set("select", "请选择备份和私钥。", "暂存空间不足", false)
		fail(w, 507, "暂存空间不足")
		return
	}
	maxArchive := int64(space.Bavail*uint64(space.Bsize)) - (64 << 20)
	r.Body = http.MaxBytesReader(w, r.Body, maxArchive+(1<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		s.set("select", "请选择备份和私钥。", "请求格式无效", false)
		fail(w, 400, "请求格式无效")
		return
	}
	var choice string
	var haveArchive, haveIdentity bool
	for {
		part, e := mr.NextPart()
		if e == io.EOF {
			break
		}
		if e != nil {
			err = e
			break
		}
		switch part.FormName() {
		case "archive":
			if haveArchive {
				err = errors.New("duplicate archive")
			} else if part.FileName() != "" {
				haveArchive = true
				err = copyPart(filepath.Join(s.stage, "archive.age"), part, maxArchive)
			}
		case "identity":
			if haveIdentity {
				err = errors.New("duplicate identity")
			} else {
				haveIdentity = true
				err = copyPart(filepath.Join(s.stage, "identity"), part, 64<<10)
			}
		case "choice":
			var b []byte
			b, err = io.ReadAll(io.LimitReader(part, 1025))
			if len(b) > 1024 {
				err = errors.New("invalid choice")
			}
			choice = string(b)
		default:
			err = errors.New("unexpected field")
		}
		_ = part.Close()
		if err != nil {
			break
		}
	}
	if err == nil && (!haveIdentity || haveArchive == (choice != "")) {
		err = errors.New("missing or ambiguous inputs")
	}
	if err == nil && choice != "" {
		if filepath.Base(choice) != choice || !strings.HasSuffix(choice, ".age") {
			err = errors.New("invalid archive")
		} else {
			var f *os.File
			f, err = os.OpenFile(filepath.Join(s.archives, choice), os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
			if err == nil {
				var info os.FileInfo
				info, err = f.Stat()
				if err == nil && (!info.Mode().IsRegular() || info.Size() > maxArchive) {
					err = errors.New("invalid archive")
				}
				if err == nil {
					var out *os.File
					out, err = os.OpenFile(filepath.Join(s.stage, "archive.age"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
					if err == nil {
						_, err = io.CopyN(out, f, info.Size())
						if e := out.Close(); err == nil {
							err = e
						}
					}
				}
				_ = f.Close()
			}
		}
	}
	if err != nil {
		s.cleanInput()
		s.set("select", "请选择备份和私钥。", "无法读取所选文件，请检查后重试。", false)
		fail(w, 400, "无法读取所选文件")
		return
	}
	s.archive = filepath.Join(s.stage, "archive.age")
	s.identity = filepath.Join(s.stage, "identity")
	s.set("inspecting", "正在验证备份、检查镜像和目标环境，请勿关闭向导。", "", true)
	s.wg.Add(1)
	go func() { defer s.wg.Done(); s.preflight() }()
	w.WriteHeader(http.StatusAccepted)
}
func (s *server) preflight() {
	summary, source, err := recordbackup.VerifyComposeBundle(s.ctx, s.archive, s.identity)
	if err != nil || source != nil {
		s.cleanInput()
		s.set("error", "备份检查未完成。", "备份或私钥无效，或备份不属于普通部署。", false)
		return
	}
	var fs unix.Statfs_t
	if err = unix.Statfs(filepath.Dir(s.target), &fs); err != nil {
		s.cleanInput()
		s.set("error", "备份检查未完成。", "无法检查目标磁盘。", false)
		return
	}
	free := fs.Bavail * uint64(fs.Bsize)
	s.mu.Lock()
	s.state.Summary = &summary
	s.state.FreeBytes = free
	s.mu.Unlock()
	if uint64(summary.Bytes) > free {
		s.cleanInput()
		s.set("error", "备份检查未完成。", "目标磁盘可用空间不足。", false)
		return
	}
	s.set("images", "正在检查恢复镜像；首次准备可能需要一些时间。", "", true)
	if err = recoveryimages.Ensure(s.ctx, s.archives, summary.Identity); err != nil {
		slog.Error("restore wizard image preflight", "error", err)
		s.cleanInput()
		s.set("error", "备份检查未完成。", "恢复镜像不可用或与备份不匹配，请检查镜像清单。", false)
		return
	}
	s.set("planning", "正在检查恢复版本和空目标。", "", true)
	_, err = composerecovery.RestorePlan(s.ctx, composerecovery.Options{ProjectDir: s.target, ProjectName: s.projectName, Archive: s.archive, IdentityPath: s.identity, DisasterRecovery: true})
	if err != nil {
		slog.Error("restore wizard plan", "error", err)
		s.cleanInput()
		s.set("error", "恢复计划未通过。", "目标、Docker 或恢复版本不符合要求；请检查终端日志与恢复环境。", false)
		return
	}
	s.set("ready", "检查通过。确认旧系统已隔离后开始恢复。", "", false)
}

type restoreRequest struct {
	Isolated         bool     `json:"isolated"`
	ExcludedSessions []string `json:"excluded_sessions"`
}

func (s *server) restore(w http.ResponseWriter, r *http.Request) {
	if !s.reserve("ready") {
		fail(w, 409, "当前步骤不可用")
		return
	}
	var req restoreRequest
	d := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
	d.DisallowUnknownFields()
	if d.Decode(&req) != nil || !req.Isolated {
		s.set("ready", "请确认旧系统已隔离。", "必须先隔离旧系统。", false)
		fail(w, 400, "必须确认隔离")
		return
	}
	s.set("applying", "正在恢复到新目录，旧部署不会被修改。", "", true)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		opts := composerecovery.Options{ProjectDir: s.target, ProjectName: s.projectName, Archive: s.archive, IdentityPath: s.identity, DisasterRecovery: true, ExcludedSessions: req.ExcludedSessions}
		if _, err := composerecovery.RestorePlan(s.ctx, opts); err != nil {
			slog.Error("restore wizard selected sessions plan", "error", err)
			s.set("ready", "恢复计划未通过，请检查排除的会话和终端日志。", "未开始恢复。", false)
			return
		}
		if _, err := composerecovery.RestoreApply(s.ctx, opts); err != nil {
			slog.Error("restore wizard apply", "error", err)
			s.cleanInput()
			s.set("error", "恢复未完成。", "恢复失败；已保留操作记录，请检查主机环境。", false)
			return
		}
		s.set("verifying", "正在验证恢复结果，目标仍保持停止。", "", true)
		if _, err := composerecovery.RestoreVerify(s.ctx, opts); err != nil {
			slog.Error("restore wizard verify", "error", err)
			s.cleanInput()
			s.set("error", "恢复验证未完成。", "验证失败；目标保持停止，请检查操作记录。", false)
			return
		}
		s.cleanInput()
		s.set("verified", "恢复并验证完成。目标保持停止；确认代理网络配置后可选择启动。", "", false)
	}()
	w.WriteHeader(http.StatusAccepted)
}
func (s *server) start(w http.ResponseWriter, r *http.Request) {
	if !s.reserve(startStages...) {
		fail(w, 409, "必须先完成恢复验证")
		return
	}
	s.set("starting", "正在按恢复的代理模式启动并等待健康检查，最长约 10 分钟。", "", true)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		if err := s.compose(s.ctx, s.target); err != nil {
			slog.Error("restore wizard startup", "error", err)
			s.set("start_error", "服务未全部启动：部分容器可能已在运行。", "请检查 Docker、恢复的代理网络和 ClamAV 状态，修正后可在此重试启动；向导结束后也可在新项目目录运行 docker compose up --detach --wait。", false)
			return
		}
		s.set("started", "服务已启动并通过容器健康检查。请检查外部 HTTPS 入口。向导约 1 分钟后自动结束，可以关闭此页面。", "", false)
	}()
	w.WriteHeader(http.StatusAccepted)
}
