package codex

import (
	"bytes"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"

	"github.com/codex-k8s/kodex/libs/go/runtimecontract"
)

// interruptedFrameConn accepts a prefix before the first write error, like a full local socket.
// interruptedFrameConn принимает начало кадра до первой ошибки записи, как переполненный локальный сокет.
type interruptedFrameConn struct {
	net.Conn
	wire      bytes.Buffer
	interrupt error
}

// SetWriteDeadline leaves timing to the test and never opens a real socket.
// SetWriteDeadline оставляет управление временем тесту, не открывая настоящий сокет.
func (conn *interruptedFrameConn) SetWriteDeadline(time.Time) error { return nil }

// Write makes partial progress once and then allows subsequent writes to expose a spliced stream.
// Write один раз передаёт часть данных и разрешает дальнейшие записи, чтобы обнаружить склейку кадров.
func (conn *interruptedFrameConn) Write(data []byte) (int, error) {
	if err := conn.interrupt; err != nil {
		conn.interrupt = nil
		n, _ := conn.wire.Write(data[:len(data)/2])
		return n, err
	}
	return conn.wire.Write(data)
}

// TestBrokerPartialWrite requires exact resumption after backpressure and permanent closure after a broken frame.
// TestBrokerPartialWrite требует продолжения с точного смещения при задержке чтения и остановки потока после повреждения кадра.
func TestBrokerPartialWrite(t *testing.T) {
	for _, cause := range []error{os.ErrDeadlineExceeded, io.ErrClosedPipe} {
		conn := &interruptedFrameConn{interrupt: cause}
		input := nativeHandshakeInput()
		w := brokerFrameWriter{writer: conn, input: &input}
		process := runtimecontract.BindProviderProcessObservation(input, runtimecontract.OpenCodeVersion)
		err := w.activity(runtimecontract.RuntimeActivity{ProviderProcess: &process})
		size := conn.wire.Len()
		finalErr := w.finish(brokerResponse{OK: true, Result: Result{Outcome: "FAILED"}})
		if errors.Is(cause, io.ErrClosedPipe) {
			if err == nil || finalErr == nil || size == 0 || conn.wire.Len() != size {
				t.Fatal("terminal frame appended to an incomplete prefix")
			}
			continue
		}
		seen := 0
		_, readErr := readBoundProviderBrokerResponse(&conn.wire, &input, providerWriterUID, func(runtimecontract.RuntimeActivity) error { seen++; return nil })
		if err != nil || finalErr != nil || readErr != nil || seen != 1 {
			t.Fatalf("frame was not continued at the accepted offset: %v %v %s %d", err, finalErr, BrokerResponseFailureCategory(readErr), seen)
		}
	}
}

// delayedFrameConn holds the first write past its deadline after the peer consumes a prefix.
// delayedFrameConn задерживает первую запись до истечения срока после чтения начала кадра.
type delayedFrameConn struct {
	net.Conn
	expired chan struct{}
	first   bool
}

// Write exercises a real blocked pipe and allows the peer to resume after the first timeout.
// Write проверяет реальную блокировку канала и возобновляет чтение после первого таймаута.
func (conn *delayedFrameConn) Write(data []byte) (int, error) {
	if !conn.first {
		conn.first = true
		defer close(conn.expired)
		if err := conn.SetWriteDeadline(time.Now().Add(250 * time.Millisecond)); err != nil {
			return 0, err
		}
	}
	return conn.Conn.Write(data)
}

// TestBrokerFramePipeBackpressure verifies the terminal proof survives a delayed reader without a repeated frame.
// TestBrokerFramePipeBackpressure проверяет получение итога при задержке чтения без повторного кадра.
func TestBrokerFramePipeBackpressure(t *testing.T) {
	input := nativeHandshakeInput()
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	if err := right.SetReadDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	conn := &delayedFrameConn{Conn: left, expired: make(chan struct{})}
	w := brokerFrameWriter{writer: conn, input: &input}
	sent := make(chan error, 1)
	go func() {
		defer left.Close()
		sent <- w.finish(brokerResponse{OK: true, Result: Result{Outcome: "FAILED"}})
	}()
	prefix := make([]byte, 7)
	if _, err := io.ReadFull(right, prefix); err != nil {
		t.Fatal(err)
	}
	select {
	case <-conn.expired:
	case <-time.After(3 * time.Second):
		t.Fatal("write timeout was not reached")
	}
	result, err := readBoundProviderBrokerResponse(io.MultiReader(bytes.NewReader(prefix), right), &input, providerWriterUID, func(runtimecontract.RuntimeActivity) error { return nil })
	if sendErr := <-sent; err != nil || sendErr != nil || result.Outcome != "FAILED" {
		t.Fatal("delayed terminal receipt was lost", err, sendErr)
	}
}
