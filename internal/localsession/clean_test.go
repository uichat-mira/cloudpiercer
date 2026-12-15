package localsession

import (
	"encoding/json"
	"os"
	"testing"
)

// Exact CASES from the pinned DC test/test-interact-output-cleaning.js,
// including the original Windows and Node 24 captures. No expected
// strings are normalized or weakened.
func TestDCOutputCleaningCases(t *testing.T) {
	raw, err := os.ReadFile("testdata/dc-output-cleaning.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Output, Input, Expected string
		ReadAtPrompt                  bool
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) == 0 {
		t.Fatal("empty oracle fixture")
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			if got := CleanProcessOutput(tc.Output, tc.Input, tc.ReadAtPrompt); got != tc.Expected {
				t.Fatalf("got %q, want %q", got, tc.Expected)
			}
		})
	}
	t.Logf("%d unmodified DC cleanup expectations", len(cases))
}
