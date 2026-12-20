package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/pion/webrtc/v4"
)

const (
	p2pChunkBytes        = 16 << 10 // Pion's DataChannel handler caps messages at 16 KiB.
	p2pBufferedThreshold = 512 << 10
)

var errP2PFallback = errors.New("P2P transfer should fall back to WebSocket")

type p2pSignalFrame struct {
	Type       string             `json:"type"`
	Kind       string             `json:"kind,omitempty"`
	Data       string             `json:"data,omitempty"`
	Bytes      int64              `json:"bytes,omitempty"`
	SHA256     string             `json:"sha256,omitempty"`
	ICEServers []webrtc.ICEServer `json:"iceServers,omitempty"`
}

type p2pSignalRead struct {
	frame p2pSignalFrame
	err   error
}

type p2pPeer struct {
	conn *websocket.Conn
	mu   sync.Mutex
	pc   *webrtc.PeerConnection
	dc   *webrtc.DataChannel

	readFrames chan p2pSignalRead
	dataFrames chan []byte
	dcOpened   chan struct{}
	dcClosed   chan struct{}
	peerFailed chan error
	stop       chan struct{}
	stopOnce   sync.Once
	openOnce   sync.Once
	closeOnce  sync.Once
	readyOnce  sync.Once

	remoteMu    sync.Mutex
	remoteSet   bool
	pendingICE  []webrtc.ICECandidateInit
	localOpen   bool
	remoteReady bool
	committed   bool
}

// tryP2PTransfer performs the optional DataChannel path. A false result means
// the server requested or the client encountered a safe fallback; the caller
// should retry the same transfer ID over the existing bounded WS relay.
func tryP2PTransfer(ctx context.Context, auth *authContext, device *localServiceDevice, transferID, side string, expectedBytes int64, expectedHash string, input *os.File, output io.Writer, leaseToken string) (bool, error) {
	query := url.Values{"side": []string{side}, "transport": []string{"p2p"}}
	conn, _, err := dialPrivateWebSocket(ctx, auth, "/api/service-transfers/"+url.PathEscape(transferID), query, device.Secret, leaseToken)
	if err != nil {
		return false, err
	}
	peer := &p2pPeer{
		conn: conn, readFrames: make(chan p2pSignalRead, 32), dataFrames: make(chan []byte, 64),
		dcOpened: make(chan struct{}), dcClosed: make(chan struct{}), peerFailed: make(chan error, 1), stop: make(chan struct{}),
	}
	committed := false
	defer func() {
		if !committed {
			_ = conn.Close(websocket.StatusPolicyViolation, "retry using websocket relay")
			waitForServerP2PFallback(ctx, peer.readFrames)
		}
		peer.stopOnce.Do(func() { close(peer.stop) })
		_ = conn.CloseNow()
		if peer.pc != nil {
			_ = peer.pc.Close()
		}
	}()
	go peer.readLoop(ctx)

	deadline := time.NewTimer(6 * time.Hour)
	defer deadline.Stop()
	for peer.pc == nil || !peer.localOpen || !peer.remoteReady {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-deadline.C:
			return false, fmt.Errorf("P2P handshake timeout")
		case err := <-peer.peerFailed:
			return false, err
		case event := <-peer.readFrames:
			if event.err != nil {
				if websocket.CloseStatus(event.err) == websocket.StatusServiceRestart {
					return false, nil
				}
				return false, event.err
			}
			if event.frame.Type == "p2p_fallback" {
				return false, nil
			}
			if event.frame.Type == "p2p_config" {
				if peer.pc != nil {
					continue
				}
				if err := peer.initialize(event.frame.ICEServers); err != nil {
					return false, err
				}
				if side == "caller" {
					if err := peer.createOffer(); err != nil {
						return false, err
					}
				}
				continue
			}
			if peer.pc == nil {
				continue
			}
			if event.frame.Type == "p2p_ready" {
				peer.remoteReady = true
				continue
			}
			if err := peer.handleSignal(event.frame); err != nil {
				return false, err
			}
		case <-peer.dcOpened:
			peer.localOpen = true
		}
	}

	if input != nil {
		if err := peer.sendFile(ctx, input, expectedBytes, expectedHash); err != nil {
			if errors.Is(err, errP2PFallback) {
				return false, nil
			}
			return false, err
		}
		committed, err = peer.waitForCommit(ctx)
		return committed, err
	}
	if output == nil {
		return false, fmt.Errorf("P2P transfer requires a source or destination")
	}
	committed, err = peer.receiveFile(ctx, output, expectedBytes, expectedHash)
	return committed, err
}

func waitForServerP2PFallback(ctx context.Context, frames <-chan p2pSignalRead) {
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case event := <-frames:
			if event.err != nil || event.frame.Type == "p2p_fallback" {
				return
			}
		case <-ctx.Done():
			return
		case <-timer.C:
			return
		}
	}
}

func (p *p2pPeer) readLoop(ctx context.Context) {
	for {
		typ, payload, err := p.conn.Read(ctx)
		if err != nil {
			p.pushSignal(ctx, p2pSignalRead{err: err})
			return
		}
		if typ != websocket.MessageText {
			p.pushSignal(ctx, p2pSignalRead{err: fmt.Errorf("P2P signaling received non-text frame")})
			return
		}
		var event p2pSignalFrame
		if err := json.Unmarshal(payload, &event); err != nil {
			p.pushSignal(ctx, p2pSignalRead{err: err})
			return
		}
		if !p.pushSignal(ctx, p2pSignalRead{frame: event}) {
			return
		}
	}
}

func (p *p2pPeer) pushSignal(ctx context.Context, event p2pSignalRead) bool {
	select {
	case p.readFrames <- event:
		return true
	case <-p.stop:
		return false
	case <-ctx.Done():
		return false
	}
}

func (p *p2pPeer) initialize(iceServers []webrtc.ICEServer) error {
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{ICEServers: iceServers})
	if err != nil {
		return err
	}
	p.pc = pc
	pc.OnICECandidate(func(candidate *webrtc.ICECandidate) {
		if candidate == nil {
			return
		}
		data, err := json.Marshal(candidate.ToJSON())
		if err != nil {
			p.fail(err)
			return
		}
		if err := p.writeSignal(p2pSignalFrame{Type: "p2p_signal", Kind: "candidate", Data: string(data)}); err != nil {
			p.fail(err)
		}
	})
	pc.OnDataChannel(func(channel *webrtc.DataChannel) { p.attachDataChannel(channel) })
	pc.OnConnectionStateChange(p.handlePeerConnectionState)
	return nil
}

func (p *p2pPeer) handlePeerConnectionState(state webrtc.PeerConnectionState) {
	// Closed is a normal local cleanup state after the DataChannel bytes and
	// Hive's transfer commit have completed. Transfer integrity and the Hive
	// signaling result determine success. A failed ICE/DTLS connection still
	// aborts the P2P attempt so the caller can use the WebSocket relay.
	if state == webrtc.PeerConnectionStateFailed {
		p.fail(fmt.Errorf("P2P connection %s", state.String()))
	}
}

func (p *p2pPeer) createOffer() error {
	channel, err := p.pc.CreateDataChannel("hive-service", nil)
	if err != nil {
		return err
	}
	p.attachDataChannel(channel)
	offer, err := p.pc.CreateOffer(nil)
	if err != nil {
		return err
	}
	if err := p.pc.SetLocalDescription(offer); err != nil {
		return err
	}
	data, err := json.Marshal(offer)
	if err != nil {
		return err
	}
	return p.writeSignal(p2pSignalFrame{Type: "p2p_signal", Kind: "offer", Data: string(data)})
}

func (p *p2pPeer) handleSignal(frame p2pSignalFrame) error {
	if frame.Type == "p2p_committed" {
		p.committed = true
		return nil
	}
	if frame.Type != "p2p_signal" {
		return nil
	}
	switch frame.Kind {
	case "offer":
		var offer webrtc.SessionDescription
		if err := json.Unmarshal([]byte(frame.Data), &offer); err != nil {
			return err
		}
		if err := p.pc.SetRemoteDescription(offer); err != nil {
			return err
		}
		if err := p.applyPendingICE(); err != nil {
			return err
		}
		answer, err := p.pc.CreateAnswer(nil)
		if err != nil {
			return err
		}
		if err := p.pc.SetLocalDescription(answer); err != nil {
			return err
		}
		data, err := json.Marshal(answer)
		if err != nil {
			return err
		}
		return p.writeSignal(p2pSignalFrame{Type: "p2p_signal", Kind: "answer", Data: string(data)})
	case "answer":
		var answer webrtc.SessionDescription
		if err := json.Unmarshal([]byte(frame.Data), &answer); err != nil {
			return err
		}
		if err := p.pc.SetRemoteDescription(answer); err != nil {
			return err
		}
		return p.applyPendingICE()
	case "candidate":
		var candidate webrtc.ICECandidateInit
		if err := json.Unmarshal([]byte(frame.Data), &candidate); err != nil {
			return err
		}
		p.remoteMu.Lock()
		if !p.remoteSet {
			p.pendingICE = append(p.pendingICE, candidate)
			p.remoteMu.Unlock()
			return nil
		}
		p.remoteMu.Unlock()
		return p.pc.AddICECandidate(candidate)
	default:
		return fmt.Errorf("unsupported P2P signal %q", frame.Kind)
	}
}

func (p *p2pPeer) applyPendingICE() error {
	p.remoteMu.Lock()
	defer p.remoteMu.Unlock()
	p.remoteSet = true
	for _, candidate := range p.pendingICE {
		if err := p.pc.AddICECandidate(candidate); err != nil {
			return err
		}
	}
	p.pendingICE = nil
	return nil
}

func (p *p2pPeer) attachDataChannel(channel *webrtc.DataChannel) {
	p.mu.Lock()
	if p.dc != nil {
		p.mu.Unlock()
		return
	}
	p.dc = channel
	p.mu.Unlock()
	channel.SetBufferedAmountLowThreshold(p2pBufferedThreshold / 2)
	channel.OnOpen(func() {
		p.openOnce.Do(func() { close(p.dcOpened) })
		p.readyOnce.Do(func() {
			if err := p.writeSignal(p2pSignalFrame{Type: "p2p_ready"}); err != nil {
				p.fail(err)
			}
		})
	})
	channel.OnMessage(func(message webrtc.DataChannelMessage) {
		if message.IsString {
			p.fail(fmt.Errorf("P2P data channel received a text frame"))
			return
		}
		chunk := append([]byte(nil), message.Data...)
		select {
		case p.dataFrames <- chunk:
		case <-p.stop:
		}
	})
	channel.OnClose(func() { p.closeOnce.Do(func() { close(p.dcClosed) }) })
}

func (p *p2pPeer) sendFile(ctx context.Context, input *os.File, expectedBytes int64, expectedHash string) error {
	if _, err := input.Seek(0, io.SeekStart); err != nil {
		return err
	}
	channel := p.dataChannel()
	if channel == nil {
		return fmt.Errorf("P2P data channel is not open")
	}
	hash := sha256.New()
	buffer := make([]byte, p2pChunkBytes)
	var sent int64
	for {
		count, readErr := input.Read(buffer)
		if count > 0 {
			if sent+int64(count) > expectedBytes {
				return fmt.Errorf("input exceeded expected length")
			}
			if err := p.sendChunk(ctx, channel, buffer[:count]); err != nil {
				return err
			}
			sent += int64(count)
			_, _ = hash.Write(buffer[:count])
		}
		if readErr != nil {
			if readErr != io.EOF {
				return readErr
			}
			break
		}
	}
	actual := hex.EncodeToString(hash.Sum(nil))
	if sent != expectedBytes || actual != expectedHash {
		return fmt.Errorf("input changed during P2P transfer")
	}
	if err := channel.Close(); err != nil {
		return err
	}
	return p.writeSignal(p2pSignalFrame{Type: "p2p_complete", Bytes: sent, SHA256: actual})
}

func (p *p2pPeer) receiveFile(ctx context.Context, output io.Writer, expectedBytes int64, expectedHash string) (bool, error) {
	hash := sha256.New()
	var received int64
	closed := false
	for !closed {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case err := <-p.peerFailed:
			return false, err
		case event := <-p.readFrames:
			if event.err != nil {
				if websocket.CloseStatus(event.err) == websocket.StatusServiceRestart {
					return false, nil
				}
				return false, event.err
			}
			if event.frame.Type == "p2p_fallback" {
				return false, nil
			}
			if event.frame.Type == "p2p_signal" {
				if err := p.handleSignal(event.frame); err != nil {
					return false, err
				}
			}
		case chunk := <-p.dataFrames:
			if int64(len(chunk)) > expectedBytes-received {
				return false, fmt.Errorf("P2P data exceeded expected length")
			}
			if _, err := output.Write(chunk); err != nil {
				return false, err
			}
			received += int64(len(chunk))
			_, _ = hash.Write(chunk)
		case <-p.dcClosed:
			closed = true
		}
	}
	// The ordered reliable channel closes after all preceding messages. Drain
	// frames already queued by the DataChannel handler before validating the final byte count.
	for {
		select {
		case chunk := <-p.dataFrames:
			if int64(len(chunk)) > expectedBytes-received {
				return false, fmt.Errorf("P2P data exceeded expected length")
			}
			if _, err := output.Write(chunk); err != nil {
				return false, err
			}
			received += int64(len(chunk))
			_, _ = hash.Write(chunk)
		default:
			goto drained
		}
	}
drained:
	actual := hex.EncodeToString(hash.Sum(nil))
	if received != expectedBytes || actual != expectedHash {
		return false, fmt.Errorf("received P2P bytes or digest mismatch")
	}
	if err := p.writeSignal(p2pSignalFrame{Type: "p2p_complete", Bytes: received, SHA256: actual}); err != nil {
		return false, err
	}
	return p.waitForCommit(ctx)
}

func (p *p2pPeer) waitForCommit(ctx context.Context) (bool, error) {
	for !p.committed {
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case err := <-p.peerFailed:
			return false, err
		case event := <-p.readFrames:
			if event.err != nil {
				if websocket.CloseStatus(event.err) == websocket.StatusServiceRestart {
					return false, nil
				}
				return false, event.err
			}
			if event.frame.Type == "p2p_fallback" {
				return false, nil
			}
			if event.frame.Type == "p2p_committed" {
				p.committed = true
			}
		}
	}
	return true, nil
}

func (p *p2pPeer) dataChannel() *webrtc.DataChannel {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dc
}

func (p *p2pPeer) sendChunk(ctx context.Context, channel *webrtc.DataChannel, chunk []byte) error {
	select {
	case err := <-p.peerFailed:
		return err
	case event := <-p.readFrames:
		if err := p.handleSendSignal(event); err != nil {
			return err
		}
	case <-p.dcClosed:
		return fmt.Errorf("P2P data channel closed")
	default:
	}
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for channel.BufferedAmount() > p2pBufferedThreshold {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-p.peerFailed:
			return err
		case event := <-p.readFrames:
			if err := p.handleSendSignal(event); err != nil {
				return err
			}
		case <-ticker.C:
		}
	}
	return channel.Send(chunk)
}

func (p *p2pPeer) handleSendSignal(event p2pSignalRead) error {
	if event.err != nil {
		if websocket.CloseStatus(event.err) == websocket.StatusServiceRestart {
			return errP2PFallback
		}
		return event.err
	}
	switch event.frame.Type {
	case "p2p_fallback":
		return errP2PFallback
	case "p2p_signal":
		return p.handleSignal(event.frame)
	default:
		return nil
	}
}

func (p *p2pPeer) writeSignal(frame p2pSignalFrame) error {
	data, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.conn.Write(ctx, websocket.MessageText, data)
}

func (p *p2pPeer) fail(err error) {
	select {
	case p.peerFailed <- err:
	default:
	}
}
