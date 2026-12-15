package localprocess

import (
	"context"
	"encoding/csv"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

func parseTasklist(text string) ([]ProcessInfo, error) {
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord = -1
	records, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	rows := make([]ProcessInfo, 0, len(records))
	for _, f := range records {
		if len(f) != 5 {
			continue
		}
		pid, err := strconv.Atoi(f[1])
		if err != nil {
			continue
		}
		rows = append(rows, ProcessInfo{PID: pid, Command: f[0], CPU: "n/a", Memory: f[4]})
	}
	return rows, nil
}
func ListProcesses(ctx context.Context) ([]ProcessInfo, error) {
	path, err := systemProgram("tasklist.exe")
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, path, "/FO", "CSV", "/NH")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return parseTasklist(strings.ToValidUTF8(string(out), "�"))
}
