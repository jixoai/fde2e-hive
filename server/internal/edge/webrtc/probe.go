package webrtc

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"net"
	"strconv"
	"time"
)

// STUN constants (RFC 5389).
const (
	stunBindingRequest  = 0x0001
	stunMagicCookie     = 0x2112A442
	stunHeaderSize      = 20
	stunTransactionSize = 12
)

// ProbeResult is the outcome of one STUN Binding probe.
type ProbeResult struct {
	Reachable bool          `json:"reachable"`
	RTT       time.Duration `json:"-"`
	RTTMs     int64         `json:"rttMs,omitempty"`
	Error     string        `json:"error,omitempty"`
}

// ProbeSTUN sends one UDP STUN Binding request (the same health probe the Node
// worker used for coturn) and checks the response magic cookie, transaction id
// and success class. It does not allocate, authenticate or consume relay
// resources.
func ProbeSTUN(ctx context.Context, host string, port int, timeout time.Duration) ProbeResult {
	if timeout <= 0 {
		timeout = 1500 * time.Millisecond
	}
	var transactionID [stunTransactionSize]byte
	if _, err := rand.Read(transactionID[:]); err != nil {
		return ProbeResult{Error: "random: " + err.Error()}
	}
	request := make([]byte, stunHeaderSize)
	binary.BigEndian.PutUint16(request[0:2], stunBindingRequest)
	binary.BigEndian.PutUint16(request[2:4], 0)
	binary.BigEndian.PutUint32(request[4:8], stunMagicCookie)
	copy(request[8:20], transactionID[:])

	address := net.JoinHostPort(host, strconv.Itoa(port))
	startedAt := time.Now()
	conn, err := net.Dial("udp4", address)
	if err != nil {
		return ProbeResult{Error: err.Error()}
	}
	defer conn.Close()

	deadline := startedAt.Add(timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	_ = conn.SetDeadline(deadline)

	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = conn.SetDeadline(time.Now())
		case <-done:
		}
	}()

	if _, err := conn.Write(request); err != nil {
		return ProbeResult{Error: err.Error()}
	}

	buffer := make([]byte, 1500)
	for {
		read, err := conn.Read(buffer)
		if err != nil {
			if context.Cause(ctx) != nil {
				return ProbeResult{Error: "timeout"}
			}
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				return ProbeResult{Error: "timeout"}
			}
			return ProbeResult{Error: err.Error()}
		}
		response := buffer[:read]
		if len(response) < stunHeaderSize {
			return ProbeResult{Error: "short response"}
		}
		if binary.BigEndian.Uint32(response[4:8]) != stunMagicCookie {
			return ProbeResult{Error: "bad magic cookie"}
		}
		if string(response[8:20]) != string(transactionID[:]) {
			continue // unrelated datagram; keep waiting for our transaction
		}
		messageType := binary.BigEndian.Uint16(response[0:2])
		classBits := ((messageType >> 7) & 0x2) | ((messageType >> 4) & 0x1)
		if classBits != 2 {
			return ProbeResult{Error: "unexpected stun class " + strconv.Itoa(int(classBits))}
		}
		rtt := time.Since(startedAt)
		return ProbeResult{Reachable: true, RTT: rtt, RTTMs: rtt.Milliseconds()}
	}
}
