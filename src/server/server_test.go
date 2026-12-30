package server

import "testing"

func TestIsSafeCmdPath(t *testing.T) {
	good := []string{
		`D:\OpenWebUi\env`,
		`C:\Users\Alice\miniconda3\Scripts\activate.bat`,
		`D:\My Apps\Open WebUI\env`,
	}
	for _, p := range good {
		if !isSafeCmdPath(p) {
			t.Errorf("isSafeCmdPath(%q) = false, want true", p)
		}
	}
	bad := []string{
		"",
		`D:\env" & calc.exe`,
		`D:\env|whoami`,
		`D:\env%PATH%`,
		"D:\\env\ncalc",
	}
	for _, p := range bad {
		if isSafeCmdPath(p) {
			t.Errorf("isSafeCmdPath(%q) = true, want false", p)
		}
	}
}
