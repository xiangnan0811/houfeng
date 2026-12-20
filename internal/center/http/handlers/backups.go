package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"time"

	"houfeng/internal/center/accessadmin"
)

const backupAPIPath = "/api/settings/backups"

var backupArchiveID = regexp.MustCompile(`^houfeng-[0-9]{8}T[0-9]{6}Z-(daily|identity|manual)-[0-9a-f]{16}\.age$`)

// BackupClient talks only to the host's fixed management socket.
type BackupClient struct{ client *http.Client }

type BackupStatus struct {
	Policy struct {
		Enabled bool `json:"enabled"`
	} `json:"policy"`
	Running  bool   `json:"running"`
	Pending  bool   `json:"pending"`
	NextAt   string `json:"next_at"`
	Error    string `json:"error"`
	Archives []struct {
		CreatedAt string `json:"created_at"`
	} `json:"archives"`
}

func NewBackupClient(socket string) *BackupClient {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", socket)
		},
		ResponseHeaderTimeout: 10 * time.Second,
	}
	return &BackupClient{client: &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

func (c *BackupClient) request(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://backup"+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.client.Do(req)
}

// Status is also used by the backup health notification worker.
func (c *BackupClient) Status(ctx context.Context) (BackupStatus, error) {
	var status BackupStatus
	response, err := c.request(ctx, http.MethodGet, backupAPIPath, nil)
	if err != nil {
		return status, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return status, fmt.Errorf("backup status unavailable")
	}
	err = json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&status)
	return status, err
}

func Backups(service *accessadmin.Service, client *BackupClient) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		path := r.URL.Path
		download := false
		switch {
		case path == backupAPIPath:
			if r.Method != http.MethodGet && r.Method != http.MethodPut {
				writeAccessAdminMethodNotAllowed(w)
				return
			}
		case path == backupAPIPath+"/run":
			if r.Method != http.MethodPost {
				writeAccessAdminMethodNotAllowed(w)
				return
			}
		case strings.HasPrefix(path, backupAPIPath+"/") && strings.HasSuffix(path, "/download"):
			if r.Method != http.MethodGet {
				writeAccessAdminMethodNotAllowed(w)
				return
			}
			id := strings.TrimSuffix(strings.TrimPrefix(path, backupAPIPath+"/"), "/download")
			if !backupArchiveID.MatchString(id) {
				writeError(w, http.StatusBadRequest, "无效的备份文件标识")
				return
			}
			download = true
		default:
			writeError(w, http.StatusNotFound, "备份资源不存在")
			return
		}
		if _, ok := requireAccessAdminSupervisor(w, r, service); !ok {
			return
		}
		var body []byte
		if r.Method == http.MethodPut || r.Method == http.MethodPost {
			var err error
			body, err = io.ReadAll(io.LimitReader(r.Body, 16385))
			if err != nil || len(body) > 16384 {
				writeError(w, http.StatusBadRequest, "无效的备份请求")
				return
			}
		}
		if client == nil {
			writeCodedError(w, http.StatusServiceUnavailable, "备份服务不可用", "backup_service_unavailable")
			return
		}
		response, err := client.request(r.Context(), r.Method, path, body)
		if err != nil {
			writeCodedError(w, http.StatusServiceUnavailable, "备份服务不可用", "backup_service_unavailable")
			return
		}
		defer response.Body.Close()
		if response.StatusCode == http.StatusOK && download {
			// The normal 30-second server deadline is too short for a complete
			// archive on a residential link. Bound this response independently.
			if err := http.NewResponseController(w).SetWriteDeadline(time.Now().Add(6 * time.Hour)); err != nil && !errors.Is(err, http.ErrNotSupported) {
				writeError(w, http.StatusServiceUnavailable, "无法准备备份下载")
				return
			}
			id := strings.TrimSuffix(strings.TrimPrefix(path, backupAPIPath+"/"), "/download")
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Disposition", `attachment; filename="`+id+`"`)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if response.ContentLength >= 0 {
				w.Header().Set("Content-Length", fmt.Sprint(response.ContentLength))
			}
			w.WriteHeader(http.StatusOK)
			_, _ = io.Copy(w, response.Body)
			return
		}
		switch response.StatusCode {
		case http.StatusOK, http.StatusAccepted, http.StatusBadRequest, http.StatusConflict, http.StatusServiceUnavailable, http.StatusNotFound:
		default:
			writeCodedError(w, http.StatusServiceUnavailable, "备份服务不可用", "backup_service_unavailable")
			return
		}
		payload, err := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
		if err != nil || len(payload) > 1<<20 || !json.Valid(payload) {
			writeCodedError(w, http.StatusServiceUnavailable, "备份服务不可用", "backup_service_unavailable")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(response.StatusCode)
		_, _ = w.Write(payload)
	})
}
