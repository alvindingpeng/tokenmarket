package pluginhost

import (
	"os/exec"
	"testing"
)

func TestHostCloseNoECHILD(t *testing.T) {
	cmd := exec.Command("sh", "-c", "cat")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start dummy process: %v", err)
	}

	h := NewHost("")
	waitDone := make(chan struct{})
	h.cmd = cmd
	h.stdin = stdin
	h.waitDone = waitDone
	go h.readStdoutLoop(cmd, stdout, waitDone)

	if err := h.Close(); err != nil {
		t.Fatalf("first Close returned error: %v", err)
	}
	if err := h.Close(); err != nil {
		t.Fatalf("second Close returned error: %v", err)
	}
}
