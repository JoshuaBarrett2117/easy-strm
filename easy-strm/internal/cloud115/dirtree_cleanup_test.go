package cloud115

import "testing"

func TestIsDirTreeFileName(t *testing.T) {
	for name, want := range map[string]bool{
		"根目录20261227215326_目录树.txt":     true,
		"影视资源20261010000739_目录树.txt":    true,
		"我的目录树.txt":                     false,
		"根目录2026122721532_目录树.txt":      false,
		"根目录20261227215326_目录树.txt.bak": false,
	} {
		if IsDirTreeFileName(name) != want {
			t.Fatalf("%s want %v", name, want)
		}
	}
}

func TestRememberDirTreeTarget(t *testing.T) {
	rememberDirTreeTarget("U_1_123", "c1")
	rememberDirTreeTarget("U_1_123", "c1")
	rememberDirTreeTarget("bogus", "c1")
	rememberDirTreeTarget("U_1_9", "")
	found := 0
	for _, target := range ExportedDirTreeTargets() {
		if target.Cookie == "c1" {
			found++
			if target.DirID != "123" {
				t.Fatalf("dir %q", target.DirID)
			}
		}
	}
	if found != 1 {
		t.Fatalf("found %d", found)
	}
}
