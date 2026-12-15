//go:build darwin || (linux && !android)

package localprocess

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
)

func TestNativeListProcesses(t *testing.T) {
	p := launch(t, ownerForTest(t), "printf 'list-ready>'; IFS= read -r line")
	waitForText(t, p, "list-ready>")
	rows, err := ListProcesses(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.PID != p.PID() {
			continue
		}
		if !strings.Contains(row.Command, "list-ready") {
			t.Fatal("owned shell command missing", row.PID)
		}
		if _, err := strconv.ParseFloat(row.CPU, 64); err != nil {
			t.Fatal("invalid CPU field", err)
		}
		if _, err := strconv.ParseFloat(row.Memory, 64); err != nil {
			t.Fatal("invalid memory field", err)
		}
		t.Log("native ps reports live session PID, command, CPU and memory")
		return
	}
	t.Fatal("owned live shell is missing from OS process list")
}

func TestListProcessesCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if rows, err := ListProcesses(ctx); len(rows) != 0 || !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled process enumeration", err)
	}
}
