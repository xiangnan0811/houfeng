package store

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/minio/minio-go/v7"
)

// OwnedClientArchiveBucket verifies the outer runner's MinIO before any dump
// can be sent to it. The workflow fixture owns the versioned bucket cleanup.
func OwnedClientArchiveBucket(t *testing.T) (*minio.Client, string) {
	t.Helper()
	if os.Getenv("HOUFENG_POSTGRES_INTEGRATION") != "1" || os.Getenv("HOUFENG_MINIO_INTEGRATION") != "1" || strings.TrimSpace(os.Getenv("HOUFENG_DATABASE_URL")) == "" {
		t.Skip("PostgreSQL and MinIO integration fixtures are required")
	}
	run := os.Getenv("HOUFENG_RECORDS_RUN_ID")
	owner := os.Getenv("HOUFENG_RECORDS_MINIO_OWNER")
	kind := os.Getenv("HOUFENG_RECORDS_MINIO_RUNNER")
	if (kind != "integration" && kind != "recovery") ||
		!regexp.MustCompile(`^[A-Za-z0-9_.-]{1,80}$`).MatchString(run) ||
		!regexp.MustCompile(`^houfeng-records-`+kind+`\.[A-Za-z0-9]+$`).MatchString(owner) {
		t.Fatal("invalid MinIO runner identity")
	}
	endpoint := os.Getenv("HOUFENG_MINIO_ENDPOINT")
	host, port, err := net.SplitHostPort(endpoint)
	portNumber, portErr := strconv.Atoi(port)
	if err != nil || host != "127.0.0.1" || portErr != nil || portNumber < 1 || portNumber > 65535 || strconv.Itoa(portNumber) != port {
		t.Fatal("MinIO endpoint must be the runner's loopback address and port")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", "ps", "--no-trunc",
		"--filter", "label=com.houfeng.records.runner="+kind,
		"--filter", "label=com.houfeng.records.run="+run,
		"--filter", "label=com.houfeng.records.owner="+owner,
		"--format", "{{.ID}}").Output()
	ids := strings.Fields(string(out))
	if err != nil || len(ids) != 1 || !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(ids[0]) {
		t.Fatal("cannot identify exactly one owned MinIO container")
	}
	format := `{{json .Id}}|{{json .Config.Labels}}|{{json .HostConfig.NetworkMode}}|{{json .Config.Image}}|{{json .Config.Cmd}}`
	data, err := exec.CommandContext(ctx, "docker", "container", "inspect", "--format", format, ids[0]).Output()
	if err != nil {
		t.Fatal("cannot inspect owned MinIO container")
	}
	parts := strings.Split(strings.TrimSpace(string(data)), "|")
	var actual, network, image string
	var labels map[string]string
	var args []string
	if len(parts) != 5 || json.Unmarshal([]byte(parts[0]), &actual) != nil ||
		json.Unmarshal([]byte(parts[1]), &labels) != nil || json.Unmarshal([]byte(parts[2]), &network) != nil ||
		json.Unmarshal([]byte(parts[3]), &image) != nil || json.Unmarshal([]byte(parts[4]), &args) != nil ||
		actual != ids[0] || network != "host" || image != "minio/minio:RELEASE.2024-12-18T13-15-44Z" ||
		labels["com.houfeng.records.runner"] != kind || labels["com.houfeng.records.run"] != run ||
		labels["com.houfeng.records.owner"] != owner || len(args) < 4 ||
		args[0] != "server" || args[1] != "/data" || args[2] != "--address" || args[3] != endpoint {
		t.Fatal("MinIO container identity or endpoint mismatch")
	}
	return newAttachmentUploadWorkflowMinIO(t)
}
