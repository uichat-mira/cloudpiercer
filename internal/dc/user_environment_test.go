package dc

import (
	"slices"
	"testing"
)

func TestUserBuildEnvironment(t *testing.T) {
	t.Setenv("CLOUDPIERCER_TEST_UNRELATED_SECRET", "private")
	if slices.Contains((Config{}).ExecutionEnvironment(t.TempDir()), "CLOUDPIERCER_TEST_UNRELATED_SECRET=private") {
		t.Fatal("service secret inherited")
	}
	for _, k := range []string{"LOCALAPPDATA", "APPDATA", "GOPATH", "GOCACHE", "JAVA_HOME", "XDG_CONFIG_HOME"} {
		t.Setenv(k, "fixture")
		if !slices.Contains((Config{}).ExecutionEnvironment(t.TempDir()), k+"=fixture") {
			t.Error(k)
		}
	}
}
