package portability

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"houfeng/internal/center/recordmarkdown"
)

func TestIsolatedDocumentPDFRendererDisablesNetworkAndKeepsHTML(t *testing.T) {
	t.Parallel()

	html, status, err := recordmarkdown.SafeDocumentHTML("# Disk notes\n\nRecovered.\n", nil)
	if err != nil || status != recordmarkdown.DocumentRenderReady {
		t.Fatalf("SafeDocumentHTML() status=%q err=%v", status, err)
	}
	pdf, err := NewIsolatedDocumentPDFRenderer("").Render(context.Background(), html)
	if err != nil {
		t.Fatalf("Render() error = %v", err)
	}
	got, err := recordmarkdown.ExtractDerivedHTML(pdf)
	if err != nil {
		t.Fatalf("ExtractDerivedHTML() error = %v", err)
	}
	if got != html || !strings.Contains(string(pdf), recordmarkdown.DerivedPDFFormatV1) {
		t.Fatal("isolated renderer drifted from SafeDocumentHTML")
	}
	command, err := recordmarkdown.NewIsolatedDerivedPDFCommand("houfeng-content-processor")
	if err != nil {
		t.Fatalf("NewIsolatedDerivedPDFCommand() error = %v", err)
	}
	if err := command.ValidateIsolation(); err != nil {
		t.Fatalf("ValidateIsolation() error = %v", err)
	}
}

func TestIsolatedDocumentPDFRendererInvokesConfiguredProcessor(t *testing.T) {
	tempRoot := t.TempDir()
	dir := t.TempDir()
	t.Setenv("TMPDIR", tempRoot)
	t.Setenv("HTTP_PROXY", "http://example.invalid")

	html, status, err := recordmarkdown.SafeDocumentHTML("# Disk notes\n\nRecovered.\n", nil)
	if err != nil || status != recordmarkdown.DocumentRenderReady {
		t.Fatalf("SafeDocumentHTML() status=%q err=%v", status, err)
	}
	want, err := recordmarkdown.WriteDerivedPDF(html)
	if err != nil {
		t.Fatalf("WriteDerivedPDF() error = %v", err)
	}
	output := filepath.Join(dir, "derived.pdf")
	if err := os.WriteFile(output, want, 0o600); err != nil {
		t.Fatalf("WriteFile(pdf) error = %v", err)
	}
	input := filepath.Join(dir, "input.html")
	if err := os.WriteFile(input, []byte(html), 0o600); err != nil {
		t.Fatalf("WriteFile(html) error = %v", err)
	}
	script := filepath.Join(dir, "houfeng-content-processor")
	scriptBody := "#!/bin/sh\n" +
		"[ \"$PWD\" = /proc ] && [ \"$HOME\" = /proc ] && [ \"$TMPDIR\" = /proc ] || exit 1\n" +
		"[ -z \"${HTTP_PROXY+x}\" ] && [ \"$1\" = render-document-pdf ] || exit 1\n" +
		"if ( : > /proc/houfeng-pdf-workspace-probe ) 2>/dev/null; then exit 1; fi\n" +
		"/usr/bin/cmp -s - \"" + input + "\" || exit 1\n/bin/cat \"" + output + "\"\n"
	if err := os.WriteFile(script, []byte(scriptBody), 0o755); err != nil {
		t.Fatalf("WriteFile(processor) error = %v", err)
	}
	got, err := NewIsolatedDocumentPDFRenderer(script).Render(context.Background(), html)
	if err != nil {
		t.Fatalf("Render(processor) error = %v", err)
	}
	extracted, err := recordmarkdown.ExtractDerivedHTML(got)
	if err != nil || extracted != html {
		t.Fatalf("processor PDF drifted: html=%q err=%v", extracted, err)
	}
	entries, err := os.ReadDir(tempRoot)
	if err != nil || len(entries) != 0 {
		t.Fatalf("renderer created temporary workspace: entries=%v err=%v", entries, err)
	}
}

func TestIsolatedDocumentPDFRendererReportsProcessorFailures(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		body string
	}{
		{name: "nonzero exit", body: "exit 1"},
		{name: "invalid output", body: "printf invalid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := filepath.Join(t.TempDir(), "processor")
			if err := os.WriteFile(script, []byte("#!/bin/sh\n"+tc.body+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if _, err := NewIsolatedDocumentPDFRenderer(script).Render(context.Background(), "<p>content</p>"); !errors.Is(err, ErrExportUnavailable) {
				t.Fatalf("Render() error = %v, want ErrExportUnavailable", err)
			}
		})
	}
}

func TestIsolatedDocumentPDFRendererRejectsCanceledContext(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := NewIsolatedDocumentPDFRenderer("").Render(ctx, "<p>content</p>"); !errors.Is(err, ErrExportUnavailable) {
		t.Fatalf("Render() error = %v, want ErrExportUnavailable", err)
	}
}

func TestIsolatedDocumentPDFRendererCancelsProcessor(t *testing.T) {
	t.Parallel()
	script := filepath.Join(t.TempDir(), "processor")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec /bin/sleep 30\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := NewIsolatedDocumentPDFRenderer(script).Render(ctx, "<p>content</p>"); !errors.Is(err, ErrExportUnavailable) {
		t.Fatalf("Render() error = %v, want ErrExportUnavailable", err)
	}
	if ctx.Err() != context.DeadlineExceeded {
		t.Fatalf("context error = %v, want deadline exceeded", ctx.Err())
	}
}
