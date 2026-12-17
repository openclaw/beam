package sink

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestHFInterpreterDiscovery(t *testing.T) {
	root := t.TempDir()
	executable, launcher, scripts := "python", "hf", "bin"
	if runtime.GOOS == "windows" {
		executable, launcher, scripts = "python.exe", "hf.exe", "Scripts"
	}
	write := func(path, content string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	check := func(hf, want string) {
		t.Helper()
		got := launcherPython(hf)
		if want != "" && got != "" && filepath.Base(got) == filepath.Base(want) {
			a, errA := os.Stat(filepath.Dir(got))
			b, errB := os.Stat(filepath.Dir(want))
			if errA == nil && errB == nil && os.SameFile(a, b) {
				return
			}
		}
		if got != want {
			t.Errorf("launcher %q: got %q, want %q", hf, got, want)
		}
	}
	home := filepath.Join(root, "SDK café")
	t.Setenv("HF_HOME", home)
	t.Setenv("HF_CLI_BIN_DIR", filepath.Join(root, "commands"))
	venv := filepath.Join(home, "cli", "venv")
	write(filepath.Join(venv, "pyvenv.cfg"), "")
	python := write(filepath.Join(venv, scripts, executable), "")
	hf := write(filepath.Join(venv, scripts, launcher), "#!/bin/sh\n")
	check(hf, python)
	check(write(filepath.Join(root, "commands", launcher), "#!/bin/sh\n"), python)
	check(write(filepath.Join(root, "unrelated", launcher), "#!/bin/sh\n"), "")
	if runtime.GOOS != "windows" {
		linked := filepath.Join(root, "linked-hf")
		if err := os.Symlink(hf, linked); err != nil {
			t.Fatal(err)
		}
		check(linked, python)
		check(write(filepath.Join(root, "shebang-hf"), "#!"+python+"\n"), python)
	}
	if hfPython(python) != python {
		t.Fatal("explicit interpreter must take precedence")
	}
}
