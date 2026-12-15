//go:build linux || darwin || windows

package localprovider

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const oracleCommit = "d8a8b1198ce7de0928b6865e92a7c0ea37ba4f6b"

// Both public MCP sessions consume the same frozen inputs and assertions.
// Normal Go CI needs no Node; live comparison is explicitly opted in.
func TestSharedDifferential(t *testing.T) {
	t.Run("native", func(t *testing.T) {
		cs, root := open(t, "read_file", "edit_block", "start_search", "get_more_search_results")
		sharedCases(t, cs, root)
	})
	if os.Getenv("CP_DC_ORACLE") == "" {
		return
	}
	t.Run("upstream", func(t *testing.T) {
		if os.Getenv("CP_DC_ORACLE") != "1" {
			t.Fatal("CP_DC_ORACLE must be 1 for live comparison")
		}
		cs, root := upstreamSession(t)
		sharedCases(t, cs, root)
	})
}

func upstreamSession(t *testing.T) (*mcp.ClientSession, string) {
	t.Helper()
	checkout, node := os.Getenv("CP_DC_CHECKOUT"), os.Getenv("CP_DC_NODE")
	if checkout == "" || node == "" {
		t.Fatal("live oracle requires CP_DC_CHECKOUT and CP_DC_NODE")
	}
	checkout, err := filepath.Abs(checkout)
	if err != nil {
		t.Fatal(err)
	}
	node, err = exec.LookPath(node)
	if err != nil {
		t.Fatal("oracle Node unavailable:", err)
	}
	node, err = filepath.Abs(node)
	if err != nil {
		t.Fatal(err)
	}
	git := func(argv ...string) []byte {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", checkout}, argv...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("oracle git %v: %v: %s", argv, err, out)
		}
		return out
	}
	if got := strings.TrimSpace(string(git("rev-parse", "HEAD"))); got != oracleCommit {
		t.Fatalf("oracle commit %s, want %s", got, oracleCommit)
	}
	git("diff", "--quiet", "HEAD", "--")
	entry := filepath.Join(checkout, "dist", "index.js")
	if _, err := os.Stat(entry); err != nil {
		t.Fatal("oracle is not built:", err)
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, home, tmp := filepath.Join(base, "work"), filepath.Join(base, "home"), filepath.Join(base, "tmp")
	for _, p := range []string{root, home, tmp} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := json.Marshal(args{
		"allowedDirectories": []string{root}, "telemetryEnabled": false,
		"welcomeOnboardingEligible": false, "pendingWelcomeOnboarding": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	seed(t, home, ".claude-server-commander/config.json", string(cfg))
	// testing.T cancels t.Context before Cleanup; keep the subprocess alive
	// until the SDK session has closed, then release its lifetime.
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, node, entry, "--no-onboarding")
	cmd.Dir = root
	// An independent HOME and explicit environment keep the oracle away
	// from the user's installed provider configuration and credentials.
	cmd.Env = []string{
		"PATH=" + filepath.Dir(node) + string(os.PathListSeparator) + os.Getenv("PATH"),
		"HOME=" + home, "USERPROFILE=" + home, "TMPDIR=" + tmp, "TEMP=" + tmp, "TMP=" + tmp,
		"XDG_CONFIG_HOME=" + filepath.Join(home, "config"),
		"DESKTOP_COMMANDER_DISABLE_TELEMETRY=1", "DC_FLAG_URL=http://127.0.0.1:9/",
		"MCP_CLIENT_DOCKER=true",
	}
	for _, key := range []string{"SystemRoot", "WINDIR", "ComSpec", "PATHEXT", "SystemDrive", "ProgramFiles", "ProgramW6432", "ProgramFiles(x86)"} {
		if value, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+value)
		}
	}
	log, err := os.Create(filepath.Join(base, "stderr.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = log.Close()
		data, err := os.ReadFile(log.Name())
		if err != nil {
			t.Error(err)
		}
		t.Logf("upstream stderr:\n%s", data)
	})
	cmd.Stderr = log
	client := mcp.NewClient(&mcp.Implementation{Name: "cloudpiercer-differential", Version: "1"}, nil)
	cs, err := client.Connect(ctx, &mcp.CommandTransport{Command: cmd, TerminateDuration: time.Second}, nil)
	if err != nil {
		t.Fatalf("oracle initialization: %v", err)
	}
	t.Cleanup(func() {
		if err := cs.Close(); err != nil {
			t.Errorf("oracle close: %v", err)
		}
	})
	t.Logf("live DC %s, Node %s", oracleCommit, node)
	return cs, root
}

type differentialAnswer struct {
	Content []struct{ Text string }
}

func differentialCall(t *testing.T, cs *mcp.ClientSession, name string, input any) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: input})
	if err != nil || r == nil {
		t.Fatalf("%s transport failure: %v", name, err)
	}
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s raw result: %s", name, raw)
	if r.IsError || len(r.Content) != 1 {
		t.Fatalf("%s unexpected result: %s", name, raw)
	}
	item, ok := r.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("%s expected one text result: %s", name, raw)
	}
	return item.Text
}

func assertText(t *testing.T, label, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s: got %q, want %q", label, got, want)
	}
}

func sharedCases(t *testing.T, cs *mcp.ClientSession, root string) {
	t.Helper()
	t.Run("file-page", func(t *testing.T) {
		const original = "lf\ncrlf\r\ncr\rblank next\n\nlast\r"
		path := seed(t, root, "mixed.txt", original)
		for line := range strings.Lines(contents(t, evidence+"rel016/read.jsonl")) {
			var row struct {
				Name   string
				Args   args
				Result differentialAnswer
			}
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				t.Fatal(err)
			}
			if row.Name == "handleReadFile" && row.Args["path"] == "mixed.txt" &&
				row.Args["offset"] == float64(2) && row.Args["length"] == float64(2) {
				if len(row.Result.Content) != 1 {
					t.Fatal("invalid read oracle")
				}
				assertText(t, "read_file page", differentialCall(t, cs, "read_file", row.Args), row.Result.Content[0].Text)
				assertText(t, "read_file leaves bytes unchanged", contents(t, path), original)
				return
			}
		}
		t.Fatal("missing REL-016 file-page sample")
	})
	t.Run("edit", func(t *testing.T) {
		z, err := zip.OpenReader(evidence + "rel014/linux-edit-evidence.zip")
		if err != nil {
			t.Fatal(err)
		}
		defer z.Close()
		data, err := fs.ReadFile(&z.Reader, "rel014-evidence/fixtures.json")
		if err != nil {
			t.Fatal(err)
		}
		var corpus struct {
			Commit string
			Cases  []struct {
				Filename string
				Request  args
				Before   []byte `json:"before_base64"`
				After    []byte `json:"after_base64"`
				Expected struct{ Returned *differentialAnswer }
			}
		}
		if err := json.Unmarshal(data, &corpus); err != nil || corpus.Commit != oracleCommit || len(corpus.Cases) != 21 {
			t.Fatal("invalid REL-014 edit corpus", err)
		}
		for _, sample := range []struct {
			index int
			name  string
		}{{0, "exact"}, {12, "ambiguous-refusal"}} {
			t.Run(sample.name, func(t *testing.T) {
				row := corpus.Cases[sample.index]
				if row.Expected.Returned == nil || len(row.Expected.Returned.Content) != 1 {
					t.Fatal("missing original edit result")
				}
				path := seed(t, root, row.Filename, string(row.Before))
				row.Request["file_path"] = row.Filename
				got := differentialCall(t, cs, "edit_block", row.Request)
				want := strings.ReplaceAll(row.Expected.Returned.Content[0].Text, "{FILE}", row.Filename)
				assertText(t, "edit_block result", strings.ReplaceAll(got, path, row.Filename), want)
				if !bytes.Equal([]byte(contents(t, path)), row.After) {
					t.Fatal("edit_block resulting file bytes differ from original oracle")
				}
				if sample.index == 12 && !bytes.Equal(row.Before, row.After) {
					t.Fatal("refusal oracle must preserve file bytes")
				}
			})
		}
	})
	// Ordinary POSIX mode regression for the former Darwin 0600-only restriction.
	if runtime.GOOS != "windows" {
		t.Run("ordinary0644", func(t *testing.T) {
			path := seed(t, root, "mode.txt", "before")
			if err := os.Chmod(path, 0644); err != nil {
				t.Fatal(err)
			}
			got := differentialCall(t, cs, "edit_block", args{"file_path": "mode.txt", "old_string": "before", "new_string": "after"})
			assertText(t, "ordinary preview", got, "[Reading 1 lines from start (total: 1 lines, 0 remaining)]\n\nafter")
			assertText(t, "ordinary bytes", contents(t, path), "after")
			info, err := os.Stat(path)
			if err != nil || info.Mode() != 0644 {
				t.Fatalf("ordinary mode changed: %v %v", info, err)
			}
		})
	}
	t.Run("fuzzy", func(t *testing.T) {
		var rows []struct {
			Name, Text, Query, Value string
			Similarity               float64
			Diff                     *string
		}
		if err := json.Unmarshal([]byte(contents(t, evidence+"rel017/fuzzy.json")), &rows); err != nil || len(rows) != 8 {
			t.Fatal("invalid REL-017 fuzzy corpus", err)
		}
		// The REL-017 gap probe: 2000 lines of source, eight-line query.
		// Freeze the previous live DC response's stable diff, not its timing.
		const line = "func example() { println(\"hello\") }\n"
		const queryLine = "func exampl() { println(\"hello\") }\n"
		const prefix = "func exampl"
		const suffix = "() { println(\"hello\") }\n"
		query, value := strings.Repeat(queryLine, 8), strings.Repeat(line, 8)
		diff := prefix + "{-" + query[len(prefix):len(query)-len(suffix)] + "-}{+" + value[len(prefix):len(value)-len(suffix)] + "+}" + suffix
		rows = append(rows, struct {
			Name, Text, Query, Value string
			Similarity               float64
			Diff                     *string
		}{"medium-source", strings.Repeat(line, 2000), query, value, 1 - 8.0/float64(len(value)), &diff})
		// Only remove the upstream timing and retired local log suffix.
		timing := regexp.MustCompile(` \(found in [0-9.]+ms\):\n\nDifferences:`)
		missTiming := regexp.MustCompile(` \(Fuzzy search completed in [0-9.]+ms\)$`)
		for _, row := range rows {
			t.Run(row.Name, func(t *testing.T) {
				name := "fuzzy-" + row.Name + ".txt"
				path := seed(t, root, name, row.Text)
				before, err := os.Stat(path)
				if err != nil {
					t.Fatal(err)
				}
				got := differentialCall(t, cs, "edit_block", args{"file_path": name, "old_string": row.Query, "new_string": "must not write"})
				got, _, _ = strings.Cut(got, "\n\nLog entry saved for analysis. Use the following command to check the log:\nCheck log: ")
				got = timing.ReplaceAllString(got, ":\n\nDifferences:")
				got = missTiming.ReplaceAllString(got, "")
				pct := int(math.Round(row.Similarity * 100))
				want := fmt.Sprintf("Search content not found in %s. The closest match was \"%s\" with only %d%% similarity, which is below the 70%% threshold.", name, row.Value, pct)
				if row.Diff != nil {
					want = fmt.Sprintf("Exact match not found, but found a similar text with %d%% similarity:\n\nDifferences:\n%s\n\nTo replace this text, use the exact text found in the file.", pct, *row.Diff)
				}
				assertText(t, "fuzzy advice", strings.ReplaceAll(got, path, name), want)
				assertText(t, "fuzzy advice leaves bytes unchanged", contents(t, path), row.Text)
				after, err := os.Stat(path)
				if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || before.Mode() != after.Mode() {
					t.Fatalf("fuzzy advice changed original: %v", err)
				}
			})
		}
	})
	t.Run("search", func(t *testing.T) {
		d := json.NewDecoder(strings.NewReader(contents(t, evidence+"rel018/linux.jsonl")))
		var fixture struct{ Fixtures map[string]string }
		if err := d.Decode(&fixture); err != nil || len(fixture.Fixtures) != 5 {
			t.Fatal("invalid search fixtures", err)
		}
		for name, data := range fixture.Fixtures {
			seed(t, root, name, data)
		}
		for d.More() {
			var row struct {
				Name string
				Args args
				Page differentialAnswer
			}
			if err := d.Decode(&row); err != nil {
				t.Fatal(err)
			}
			if row.Name != "content-default" {
				continue
			}
			if len(row.Page.Content) != 1 {
				t.Fatal("invalid search oracle")
			}
			row.Args["path"] = root
			initial := differentialCall(t, cs, "start_search", row.Args)
			first, _, _ := strings.Cut(initial, "\n")
			m := header.FindStringSubmatch(first)
			if m == nil || m[1] != "content" {
				t.Fatal("missing search handle:", first)
			}
			id := m[2]
			limit := time.Now().Add(15 * time.Second)
			for {
				page := differentialCall(t, cs, "get_more_search_results", args{"sessionId": id, "offset": 0, "length": 20})
				if strings.Contains(page, "\nStatus: COMPLETED\n") {
					got := normalizeSearch(page, id, root)
					want := normalizeSearch(row.Page.Content[0].Text, "<ID>", "<ROOT>")
					g, rows := splitPage(got)
					w, expected := splitPage(want)
					assertText(t, "search completed page metadata", g, w)
					// Upstream reports native paths; the frozen sample uses
					// slash paths. Normalize only the pathname, never match text.
					if runtime.GOOS == "windows" {
						for i, row := range rows {
							if name, rest, ok := strings.Cut(row, ":"); ok {
								rows[i] = strings.ReplaceAll(name, "\\", "/") + ":" + rest
							}
						}
					}
					slices.Sort(rows)
					slices.Sort(expected)
					if !slices.Equal(rows, expected) {
						t.Fatalf("search rows: got %q, want %q", rows, expected)
					}
					return
				}
				if time.Now().After(limit) {
					t.Fatal("search did not complete:", page)
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
		t.Fatal("missing REL-018 content-default sample")
	})
}

var searchRuntimeLine = regexp.MustCompile("(?m)^Runtime: [^\\n]*\\n")

func normalizeSearch(s, id, root string) string {
	// The public Go provider intentionally uses root-relative result paths
	// and omits runtime. Keep all other result/status/page text intact.
	s = strings.Replace(s, "Search session: "+id+"\n", "Search session: <ID>\n", 1)
	s = strings.ReplaceAll(s, root+string(filepath.Separator), "")
	s = strings.ReplaceAll(s, root+"/", "")
	return searchRuntimeLine.ReplaceAllString(s, "")
}
