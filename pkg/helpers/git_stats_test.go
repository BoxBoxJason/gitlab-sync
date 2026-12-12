package helpers

import (
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
)

// The counters are process-wide and other tests run concurrently, so these tests
// only check that the counters grew by at least what they caused.

func TestGitStatsCountCloneAndPush(t *testing.T) {
	t.Parallel()

	srcDir, destDir := t.TempDir(), t.TempDir()
	seedBareRepo(t, srcDir)

	_, err := git.PlainInit(destDir, true)
	if err != nil {
		t.Fatalf("failed to initialize the destination: %v", err)
	}

	before := GitStatsSnapshot()

	err = MirrorRepo(nil, fileScheme+srcDir, fileScheme+destDir, nil, nil, MirrorPushOptions{}, nil)
	if err != nil {
		t.Fatalf("MirrorRepo: %v", err)
	}

	after := GitStatsSnapshot()

	if after.Clones < before.Clones+1 {
		t.Errorf("clones went from %d to %d, want at least one more", before.Clones, after.Clones)
	}

	if after.Pushes < before.Pushes+1 {
		t.Errorf("pushes went from %d to %d, want at least one more", before.Pushes, after.Pushes)
	}
}

func TestGitStatsCountConnectionBytes(t *testing.T) {
	t.Parallel()

	client, server := net.Pipe()
	t.Cleanup(func() {
		closeErr := errors.Join(client.Close(), server.Close())
		if closeErr != nil {
			t.Log(closeErr)
		}
	})

	conn := &idleTimeoutConn{Conn: client, timeout: time.Minute}
	payload := []byte("0032want 0123456789012345678901234567890123456789\n")

	go func() {
		// Echo what the client sends back to it.
		buffer := make([]byte, len(payload))

		_, readErr := io.ReadFull(server, buffer)
		if readErr != nil {
			return
		}

		_, writeErr := server.Write(buffer)
		if writeErr != nil {
			t.Error(writeErr)
		}
	}()

	before := GitStatsSnapshot()

	if _, err := conn.Write(payload); err != nil {
		t.Fatalf("write: %v", err)
	}

	if _, err := io.ReadFull(conn, make([]byte, len(payload))); err != nil {
		t.Fatalf("read: %v", err)
	}

	after := GitStatsSnapshot()
	size := int64(len(payload))

	if after.BytesSent < before.BytesSent+size {
		t.Errorf("bytes sent went from %d to %d, want at least %d more", before.BytesSent, after.BytesSent, size)
	}

	if after.BytesReceived < before.BytesReceived+size {
		t.Errorf("bytes received went from %d to %d, want at least %d more", before.BytesReceived, after.BytesReceived, size)
	}
}
