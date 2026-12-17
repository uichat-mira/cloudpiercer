package deviceinfo

import "testing"

func TestHeader(t *testing.T) {
	i := Info{Hostname: "Tomz 的电脑", OS: "darwin", Arch: "arm64"}
	if Decode(i.Encode()) != i {
		t.Fatal("unicode name lost")
	}
	for _, s := range []string{"", "invalid!"} {
		if Decode(s) != (Info{}) {
			t.Fatal("invalid metadata")
		}
	}
	if systemName("fallback", "/missing-cp049") != "fallback" {
		t.Fatal("system name fallback")
	}
}
