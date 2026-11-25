package contest

import (
	"context"
	"strings"
	"testing"
	"time"

	"harness/internal/extract"
	"harness/internal/extract/pdftest"
)

// The runner hands attached documents to a worker process, which is its own
// executable started again; in a test that executable is this test binary. It
// has to be a worker then and nothing else. It once ran its tests again
// instead, and every one of them started more workers. If that ever breaks,
// this test fails and that is all that happens: a process started as a worker
// cannot start workers (internal/extract).
func TestThisTestBinaryParsesAttachmentsAsAWorker(t *testing.T) {
	doc, err := extract.Bytes(context.Background(), extract.KindPDF, pdftest.Text("Rules: teams of up to four students may enter."),
		extract.Limits{MaxPages: 5, MaxChars: 1000, Timeout: 30 * time.Second})
	if err != nil || !strings.Contains(doc.Text, "teams of up to four students") {
		t.Fatalf("doc=%+v err=%v", doc, err)
	}
}
