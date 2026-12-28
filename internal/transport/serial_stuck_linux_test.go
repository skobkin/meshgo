package transport

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// ptyQuiet is how long the pseudo terminal must stay silent to count as drained.
const ptyQuiet = 100 * time.Millisecond

// ptyReadBuffer is what the master holds ready to be read, which no flush of the
// other end takes back.
const ptyReadBuffer = 4096

// newPTY opens a pseudo terminal: a real port, whose other end is the master.
func newPTY(t *testing.T) (*os.File, string) {
	t.Helper()
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		t.Skipf("no pseudo terminals: %v", err)
	}
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		_ = unix.Close(fd)
		t.Skipf("unlock pseudo terminal: %v", err)
	}
	number, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		_ = unix.Close(fd)
		t.Skipf("pseudo terminal number: %v", err)
	}
	master := os.NewFile(uintptr(fd), "ptmx")
	// Closing it also ends writes which a failed test left stuck.
	t.Cleanup(func() { _ = master.Close() })

	return master, fmt.Sprintf("/dev/pts/%d", number)
}

func connectPTY(t *testing.T, tr *SerialTransport) {
	t.Helper()
	if err := tr.Connect(t.Context()); err != nil {
		t.Fatalf("connect: %v", err)
	}
}

func writeWithin(t *testing.T, tr *SerialTransport, timeout time.Duration, payload []byte) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()

	return tr.WriteFrame(ctx, payload)
}

// markedPayload is unlike any other, up to its very last byte.
func markedPayload(name string) []byte {
	marker := "<" + name + ">"

	return []byte(marker + strings.Repeat(".", 400-2*len(marker)) + marker)
}

func wantFrame(t *testing.T, payload []byte) []byte {
	t.Helper()
	frame, err := encodeFrame(payload)
	if err != nil {
		t.Fatalf("encode: %v", err)
	}

	return frame
}

// fillPort writes frames until one gets stuck, as nothing reads the master.
// It returns the frames which went out whole, and the stuck one.
func fillPort(t *testing.T, tr *SerialTransport, name string) (whole []byte, stuck []byte) {
	t.Helper()
	for i := range 1000 {
		payload := markedPayload(fmt.Sprintf("%s-%d", name, i))
		ctx, cancel := context.WithCancel(t.Context())
		result := make(chan error, 1)
		go func() { result <- tr.WriteFrame(ctx, payload) }()
		var err error
		select {
		case err = <-result:
		case <-time.After(50 * time.Millisecond):
			// It may only be slow. A writer on a full port never finishes.
			select {
			case err = <-result:
			case <-time.After(150 * time.Millisecond):
				cancel()
				err = <-result
			}
		}
		cancel()
		switch {
		case err == nil:
			whole = append(whole, wantFrame(t, payload)...)
		case errors.Is(err, context.Canceled):
			return whole, wantFrame(t, payload)
		default:
			t.Fatalf("write %d: %v", i, err)
		}
	}
	t.Fatal("the port never filled up")

	return nil, nil
}

// drainPTY reads the master until it is quiet, and has sent at least up to end.
func drainPTY(master *os.File, end []byte) []byte {
	var got []byte
	buf := make([]byte, 4096)
	limit := time.Now().Add(10 * time.Second)
	for time.Now().Before(limit) {
		_ = master.SetReadDeadline(time.Now().Add(ptyQuiet))
		n, err := master.Read(buf)
		got = append(got, buf[:n]...)
		if err != nil {
			// Quiet, or no one has the other end open.
			if bytes.HasSuffix(got, end) {
				break
			}
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				time.Sleep(ptyQuiet / 10)
			}
		}
	}

	return got
}

// checkCutOff checks that got is a beginning of what was written, which doesn't
// reach the end of the stuck frame. The whole frames needn't all be there:
// Close discards what the port had not sent yet, and on a pseudo terminal that
// includes what the master had not read.
func checkCutOff(t *testing.T, got, whole, stuck []byte) {
	t.Helper()
	written := slices.Concat(whole, stuck)
	if len(got) >= len(written) || !bytes.HasPrefix(written, got) {
		t.Fatalf("got %d bytes of the closed connection ending in %q, want a beginning of the %d written",
			len(got), got[max(0, len(got)-len(stuck)):], len(written))
	}
}

// writers counts the goroutines which are still writing to a port.
func writers() int {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	count := 0
	for goroutine := range strings.SplitSeq(string(buf), "\n\n") {
		if strings.Contains(goroutine, "transport.(*serialWrites).") {
			count++
		}
	}

	return count
}

func waitNoWriters(t *testing.T) {
	t.Helper()
	limit := time.Now().Add(2 * time.Second)
	for writers() > 0 {
		if time.Now().After(limit) {
			t.Fatalf("%d writers left after close", writers())
		}
		time.Sleep(time.Millisecond)
	}
}

// descriptors lists what the process has open for path.
func descriptors(t *testing.T, path string) []string {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Skipf("list descriptors: %v", err)
	}
	var found []string
	for _, entry := range entries {
		if target, err := os.Readlink("/proc/self/fd/" + entry.Name()); err == nil && target == path {
			found = append(found, entry.Name())
		}
	}

	return found
}

func TestSerialRoundTripOverAPTY(t *testing.T) {
	master, path := newPTY(t)
	tr := NewSerialTransport(path, 115200)
	connectPTY(t, tr)
	defer func() { _ = tr.Close() }()

	out := markedPayload("out")
	if err := writeWithin(t, tr, 5*time.Second, out); err != nil {
		t.Fatalf("write: %v", err)
	}
	if got, want := drainPTY(master, wantFrame(t, out)), wantFrame(t, out); !bytes.Equal(got, want) {
		t.Fatalf("sent %q, want %q", got, want)
	}

	in := markedPayload("in")
	if _, err := master.Write(wantFrame(t, in)); err != nil {
		t.Fatalf("write to the master: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	got, err := tr.ReadFrame(ctx)
	if err != nil || !bytes.Equal(got, in) {
		t.Fatalf("read %q, %v", got, err)
	}
}

func TestSerialConnectSaysWhyThePortDidNotOpen(t *testing.T) {
	path := t.TempDir() + "/missing"
	err := NewSerialTransport(path, 115200).Connect(t.Context())
	if !errors.Is(err, fs.ErrNotExist) || !strings.Contains(err.Error(), path) {
		t.Fatalf("connect: %v", err)
	}
}

// The last whole frame, such as a reboot command, must still go out.
func TestSerialCloseKeepsTheLastFrameOverAPTY(t *testing.T) {
	master, path := newPTY(t)
	tr := NewSerialTransport(path, 115200)
	connectPTY(t, tr)
	payload := markedPayload("reboot")
	if err := writeWithin(t, tr, 5*time.Second, payload); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := tr.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	if got, want := drainPTY(master, wantFrame(t, payload)), wantFrame(t, payload); !bytes.Equal(got, want) {
		t.Fatalf("sent %q, want %q", got, want)
	}
}

// Nothing of a frame which was abandoned may go out once its connection is
// closed, neither before the port is opened again nor after.
func TestSerialAbandonedWriteEndsWithItsConnection(t *testing.T) {
	master, path := newPTY(t)
	tr := NewSerialTransport(path, 115200)
	defer func() { _ = tr.Close() }()

	for round := range 4 {
		connectPTY(t, tr)
		whole, stuck := fillPort(t, tr, fmt.Sprintf("old-%d", round))

		started := time.Now()
		if err := tr.Close(); err != nil {
			t.Fatalf("round %d: close: %v", round, err)
		}
		if took := time.Since(started); took > 5*time.Second {
			t.Fatalf("round %d: close with a stuck write took %v", round, took)
		}
		waitNoWriters(t)
		if open := descriptors(t, path); len(open) != 0 {
			t.Fatalf("round %d: descriptors left open: %v", round, open)
		}

		next := markedPayload(fmt.Sprintf("new-%d", round))
		nextFrame := wantFrame(t, next)
		// Either what the closed connection left is read before the port is
		// opened again, or only afterwards, together with the new frame.
		var before []byte
		if round%2 == 1 {
			before = drainPTY(master, nil)
		}
		connectPTY(t, tr)
		drained := make(chan []byte, 1)
		go func() { drained <- drainPTY(master, nextFrame) }()
		if err := writeWithin(t, tr, 5*time.Second, next); err != nil {
			t.Fatalf("round %d: write to the new connection: %v", round, err)
		}
		got := <-drained
		if !bytes.HasSuffix(got, nextFrame) {
			t.Fatalf("round %d: the new frame did not arrive whole at the end of %d bytes: %q",
				round, len(got), got[max(0, len(got)-2*len(nextFrame)):])
		}
		old := got[:len(got)-len(nextFrame)]
		if round%2 == 1 {
			if len(old) != 0 {
				t.Fatalf("round %d: sent after the reopen: %q", round, old)
			}
			old = before
		}
		checkCutOff(t, old, whole, stuck)
		if err := tr.Close(); err != nil {
			t.Fatalf("round %d: close again: %v", round, err)
		}
	}
}

// The port may take the rest of an abandoned frame before Close. It was still
// reported as failed, so what Close can still take back of it may not arrive.
// That is all but what the master's read buffer holds. Where the writer's last
// chunk falls varies, and so does whether the end is in that buffer already.
func TestSerialAbandonedFrameWhichFinishedIsDiscarded(t *testing.T) {
	master, path := newPTY(t)
	tr := NewSerialTransport(path, 115200)
	defer func() { _ = tr.Close() }()

	discarded := 0
	// Four rounds, and more if none of them lost the end of its frame.
	for round := 0; round < 4 || discarded == 0 && round < 8; round++ {
		connectPTY(t, tr)
		// More than the pseudo terminal holds, so that the writer finishes
		// while the end of the frame is still on the way.
		marker := fmt.Sprintf("<late-%d>", round)
		payload := []byte(marker + strings.Repeat(".", 22000+2500*round) + marker)
		stuck := wantFrame(t, payload)
		if err := writeWithin(t, tr, 200*time.Millisecond, payload); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("round %d: stuck write: %v", round, err)
		}
		read := readUntilWritten(t, master, tr)
		if err := tr.Close(); err != nil {
			t.Fatalf("round %d: close: %v", round, err)
		}

		connectPTY(t, tr)
		next := markedPayload(fmt.Sprintf("fresh-%d", round))
		nextFrame := wantFrame(t, next)
		drained := make(chan []byte, 1)
		go func() { drained <- drainPTY(master, nextFrame) }()
		if err := writeWithin(t, tr, 5*time.Second, next); err != nil {
			t.Fatalf("round %d: write to the new connection: %v", round, err)
		}
		old, ok := bytes.CutSuffix(<-drained, nextFrame)
		if !ok {
			t.Fatalf("round %d: the new frame did not arrive whole", round)
		}
		got := slices.Concat(read, old)
		if len(old) > ptyReadBuffer || !bytes.HasPrefix(stuck, got) {
			t.Fatalf("round %d: %d bytes arrived after the reopen, %d of the %d of the abandoned frame in all",
				round, len(old), len(got), len(stuck))
		}
		if len(got) < len(stuck) {
			discarded++
		}
		if err := tr.Close(); err != nil {
			t.Fatalf("round %d: close again: %v", round, err)
		}
	}
	if discarded == 0 {
		t.Fatal("the end of no abandoned frame was discarded")
	}
}

// readUntilWritten reads the master a little at a time, until the port has taken
// all of the stuck frame.
func readUntilWritten(t *testing.T, master *os.File, tr *SerialTransport) []byte {
	t.Helper()
	tr.writes.mu.Lock()
	ended := tr.writes.ended
	tr.writes.mu.Unlock()

	var got []byte
	buf := make([]byte, 512)
	for range 1000 {
		select {
		case <-ended:
			return got
		case <-time.After(2 * time.Millisecond):
		}
		_ = master.SetReadDeadline(time.Now().Add(ptyQuiet))
		n, err := master.Read(buf)
		if err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("read the master: %v", err)
		}
		got = append(got, buf[:n]...)
	}
	t.Fatal("the stuck write never ended")

	return nil
}

// Within one connection a stuck frame may still go out, and nothing gets mixed
// with it.
func TestSerialWriteRecoversWhenThePortDrains(t *testing.T) {
	master, path := newPTY(t)
	tr := NewSerialTransport(path, 115200)
	connectPTY(t, tr)
	defer func() { _ = tr.Close() }()

	for round := range 2 {
		whole, stuck := fillPort(t, tr, fmt.Sprintf("slow-%d", round))
		next := markedPayload(fmt.Sprintf("later-%d", round))
		nextFrame := wantFrame(t, next)
		drained := make(chan []byte, 1)
		go func() { drained <- drainPTY(master, nextFrame) }()
		if err := writeWithin(t, tr, 5*time.Second, next); err != nil {
			t.Fatalf("round %d: write after the port drained: %v", round, err)
		}
		if got, want := <-drained, slices.Concat(whole, stuck, nextFrame); !bytes.Equal(got, want) {
			t.Fatalf("round %d: got %d bytes, want %d with intact frames", round, len(got), len(want))
		}
	}
}
