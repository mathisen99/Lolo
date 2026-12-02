package v1

import (
	"path/filepath"
	"testing"
)

func TestToolSocketSurvivesWorkerRuntimeCleanup(t *testing.T) {
	runtime := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", runtime)
	t.Setenv("LOLO_WORKER_SOCKET", "")
	t.Setenv("LOLO_TOOL_SOCKET", "")
	if filepath.Dir(ToolSocket()) == filepath.Dir(Socket()) || filepath.Dir(filepath.Dir(ToolSocket())) != runtime {
		t.Fatal("tool socket must live in a separate private runtime directory")
	}
	override := filepath.Join(runtime, "gateway-test", "alternate.sock")
	t.Setenv("LOLO_TOOL_SOCKET", override)
	if ToolSocket() != override {
		t.Fatal("custom socket ignored")
	}
}
