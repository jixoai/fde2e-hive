package webrtc

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"

	"github.com/pion/logging"
	"github.com/pion/turn/v5"
)

// TURN defaults mirroring the production coturn command line
// (deploy/hive/docker-compose.yml): realm fde2e.com, port 3479, relay range
// 49310-49350.
const (
	DefaultTURNRealm    = "fde2e.com"
	DefaultTURNPort     = 3479
	DefaultRelayMinPort = 49310
	DefaultRelayMaxPort = 49350
	DefaultListenIP     = "0.0.0.0"
)

// TURNConfig configures the embedded TURN server.
type TURNConfig struct {
	// Realm is the TURN authentication realm.
	Realm string
	// Secret is the coturn static-auth-secret used for REST credentials.
	// Exactly one of Secret or StaticUsername/StaticPassword must be set.
	Secret string
	// StaticUsername/StaticPassword enable an optional long-term static
	// credential for operators/tests.
	StaticUsername string
	StaticPassword string

	// ListenIP is the interface the TURN TCP/UDP listeners bind to.
	ListenIP string
	// Port is the TURN listener port; 0 lets the OS pick one (tests).
	Port int
	// DisableTCP turns off the TCP listener (UDP remains).
	DisableTCP bool

	// RelayIP is the address returned to clients in the relay allocation
	// (TURN_EXTERNAL_IP behind NAT). Defaults to ListenIP when it is a
	// concrete loopback address; wildcard listeners require an explicit value.
	RelayIP      net.IP
	RelayMinPort uint16
	RelayMaxPort uint16

	// Peer is the peer-IP permission policy (private/loopback denial by
	// default).
	Peer PeerPolicy

	// LoggerFactory overrides pion's logger factory. When nil, LogWriter and
	// LogLevel are used to build one (LogWriter nil discards logs).
	LoggerFactory logging.LoggerFactory
	LogWriter     io.Writer
	LogLevel      logging.LogLevel
	// LogLevelSet distinguishes an explicit level from the zero value
	// (LogLevelDisabled is 0); when false the default is warn.
	LogLevelSet bool
}

// TURNServer is a running pion/turn server.
type TURNServer struct {
	udpAddr net.Addr
	tcpAddr net.Addr
	srv     *turn.Server

	closeOnce sync.Once
	closeErr  error
}

// NewTURNServer binds the listeners and starts the TURN server. The caller
// must Close it; tests use ListenIP 127.0.0.1 and Port 0.
func NewTURNServer(cfg TURNConfig) (*TURNServer, error) {
	if cfg.Realm == "" {
		cfg.Realm = DefaultTURNRealm
	}
	if cfg.Secret == "" && (cfg.StaticUsername == "" || cfg.StaticPassword == "") {
		return nil, errors.New("turn: REST secret or static credentials are required")
	}
	if cfg.ListenIP == "" {
		cfg.ListenIP = DefaultListenIP
	}
	if cfg.RelayMinPort == 0 && cfg.RelayMaxPort == 0 {
		cfg.RelayMinPort = DefaultRelayMinPort
		cfg.RelayMaxPort = DefaultRelayMaxPort
	}
	if cfg.RelayMinPort == 0 || cfg.RelayMaxPort == 0 || cfg.RelayMinPort > cfg.RelayMaxPort {
		return nil, fmt.Errorf("turn: invalid relay port range %d-%d", cfg.RelayMinPort, cfg.RelayMaxPort)
	}
	if cfg.RelayIP == nil {
		listenAddr, err := net.ResolveIPAddr("ip4", cfg.ListenIP)
		if err != nil {
			return nil, fmt.Errorf("turn: resolve listen ip: %w", err)
		}
		if listenAddr.IP.IsLoopback() {
			cfg.RelayIP = listenAddr.IP
		} else if listenAddr.IP.IsUnspecified() {
			return nil, errors.New("turn: TURN_EXTERNAL_IP (or RelayIP) is required when listening on a wildcard address")
		} else {
			cfg.RelayIP = listenAddr.IP
		}
	}

	loggerFactory := cfg.LoggerFactory
	if loggerFactory == nil {
		writer := cfg.LogWriter
		if writer == nil {
			writer = io.Discard
		}
		level := cfg.LogLevel
		if !cfg.LogLevelSet {
			level = logging.LogLevelWarn
		}
		loggerFactory = &logging.DefaultLoggerFactory{Writer: writer, DefaultLogLevel: level}
	}
	logger := loggerFactory.NewLogger("turn")

	address := net.JoinHostPort(cfg.ListenIP, strconv.Itoa(cfg.Port))
	var listenConfig net.ListenConfig
	udpConn, err := listenConfig.ListenPacket(context.Background(), "udp4", address)
	if err != nil {
		return nil, fmt.Errorf("turn: listen udp %s: %w", address, err)
	}

	var tcpListener net.Listener
	if !cfg.DisableTCP {
		tcpListener, err = listenConfig.Listen(context.Background(), "tcp4", address)
		if err != nil {
			_ = udpConn.Close()
			return nil, fmt.Errorf("turn: listen tcp %s: %w", address, err)
		}
	}

	relayGenerator := &turn.RelayAddressGeneratorPortRange{
		RelayAddress: cfg.RelayIP,
		MinPort:      cfg.RelayMinPort,
		MaxPort:      cfg.RelayMaxPort,
		Address:      cfg.ListenIP,
	}

	permission := turn.PermissionHandler(func(_ net.Addr, peerIP net.IP) bool {
		return cfg.Peer.AllowPeer(peerIP)
	})
	auth := buildTURNAuthHandler(cfg, logger)

	serverConfig := turn.ServerConfig{
		PacketConnConfigs: []turn.PacketConnConfig{{
			PacketConn:            udpConn,
			RelayAddressGenerator: relayGenerator,
			PermissionHandler:     permission,
		}},
		Realm:         cfg.Realm,
		AuthHandler:   auth,
		LoggerFactory: loggerFactory,
	}
	if tcpListener != nil {
		serverConfig.ListenerConfigs = []turn.ListenerConfig{{
			Listener:              tcpListener,
			RelayAddressGenerator: relayGenerator,
			PermissionHandler:     permission,
		}}
	}

	server, err := turn.NewServer(serverConfig)
	if err != nil {
		_ = udpConn.Close()
		if tcpListener != nil {
			_ = tcpListener.Close()
		}
		return nil, fmt.Errorf("turn: start server: %w", err)
	}

	result := &TURNServer{srv: server, udpAddr: udpConn.LocalAddr()}
	if tcpListener != nil {
		result.tcpAddr = tcpListener.Addr()
	}
	return result, nil
}

// buildTURNAuthHandler composes the optional static long-term credential with
// the coturn-compatible REST handler.
func buildTURNAuthHandler(cfg TURNConfig, logger logging.LeveledLogger) turn.AuthHandler {
	var rest turn.AuthHandler
	if cfg.Secret != "" {
		rest = turn.LongTermTURNRESTAuthHandler(cfg.Secret, logger)
	}
	staticUsername := cfg.StaticUsername
	staticPassword := cfg.StaticPassword
	return func(attributes *turn.RequestAttributes) (string, []byte, bool) {
		if staticUsername != "" && staticPassword != "" {
			if subtle.ConstantTimeCompare([]byte(attributes.Username), []byte(staticUsername)) == 1 {
				return attributes.Username,
					turn.GenerateAuthKey(attributes.Username, attributes.Realm, staticPassword),
					true
			}
		}
		if rest == nil {
			return "", nil, false
		}
		return rest(attributes)
	}
}

// UDPAddr is the connected UDP listener address (clients use it as
// TURNServerAddr).
func (s *TURNServer) UDPAddr() net.Addr {
	return s.udpAddr
}

// TCPAddr is the TCP listener address (nil when TCP is disabled).
func (s *TURNServer) TCPAddr() net.Addr {
	return s.tcpAddr
}

// AllocationCount reports the live allocation count (diagnostics).
func (s *TURNServer) AllocationCount() int {
	return s.srv.AllocationCount()
}

// Close stops the server and releases every listener. Idempotent.
func (s *TURNServer) Close() error {
	s.closeOnce.Do(func() {
		if s.srv != nil {
			s.closeErr = s.srv.Close()
		}
	})
	return s.closeErr
}

// ServerAddress builds the "host:port" form used by TURN clients from an
// addr (loopback for tests, the public host in production).
func ServerAddress(host string, port int) string {
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// StartupSummary is a small, secret-free description of the running TURN
// server for logs.
func (s *TURNServer) StartupSummary() (udp string, tcp string) {
	udp = s.udpAddr.String()
	if s.tcpAddr != nil {
		tcp = s.tcpAddr.String()
	}
	return udp, tcp
}
