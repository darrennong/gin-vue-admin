package rs232

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"

	rs232Model "github.com/flipped-aurora/gin-vue-admin/server/model/rs232"
)

const (
	roleDevice            = "device"
	heartbeatMark         = "\x1B]P4HB\x07"
	key0Mark              = "\x1B]P4KEY0\x07"
	mcuTimeoutMark        = "\x1B]P4MCUTO\x07"
	defaultHeartbeatLimit = 30 * time.Second
	framePreviewMax       = 256
	frameKeepMax          = 200
)

var relayManager = newRelayManager()

var deviceHeartbeatTimeout = defaultHeartbeatLimit

type RelayService struct{}

type relayEndpoint struct {
	id        int64
	role      string
	conn      net.Conn
	remote    string
	connected bool
	since     time.Time
}

type relayManagerState struct {
	running      bool
	deviceListen string
	startedAt    *time.Time
	device       relayEndpoint
	bytes        map[string]int64
	frames       []rs232Model.RelayFrame
	upgrade      rs232Model.DirectUpgradeStatus
	savedBin     rs232Model.SavedUpgradeBin
	lastError    string
}

type relayManagerImpl struct {
	mu               sync.Mutex
	deviceWriteMu    sync.Mutex
	cancel           context.CancelFunc
	upgradeCancel    context.CancelFunc
	upgradeResponses chan []byte
	state            relayManagerState
	incoming         chan relayEndpoint
	nextID           int64
}

func newRelayManager() *relayManagerImpl {
	return &relayManagerImpl{
		state: relayManagerState{
			bytes:    newRelayByteCounters(),
			savedBin: loadSavedDirectUpgradeBinStatus(),
		},
	}
}

func newRelayByteCounters() map[string]int64 {
	return map[string]int64{
		"device_key0":        0,
		"device_mcu_timeout": 0,
		"device_to_server":   0,
		"server_to_device":   0,
	}
}

func (s *RelayService) Start(config rs232Model.RelayConfig) (rs232Model.RelayStatus, error) {
	return relayManager.start(config)
}

func (s *RelayService) Stop() rs232Model.RelayStatus {
	return relayManager.stop()
}

func (s *RelayService) Status() rs232Model.RelayStatus {
	return relayManager.status()
}

func (m *relayManagerImpl) start(config rs232Model.RelayConfig) (rs232Model.RelayStatus, error) {
	deviceListen := strings.TrimSpace(config.DeviceListen)
	if deviceListen == "" {
		deviceListen = ":4001"
	}

	m.mu.Lock()
	if m.state.running {
		status := m.snapshotLocked()
		m.mu.Unlock()
		return status, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	startedAt := time.Now()
	m.cancel = cancel
	m.incoming = make(chan relayEndpoint)
	m.nextID = 0
	m.state = relayManagerState{
		running:      true,
		deviceListen: deviceListen,
		startedAt:    &startedAt,
		bytes:        newRelayByteCounters(),
		savedBin:     loadSavedDirectUpgradeBinStatus(),
	}
	m.mu.Unlock()

	errs := make(chan error, 1)
	go m.runHub(ctx)
	go m.listen(ctx, roleDevice, deviceListen, errs)
	go func() {
		err := <-errs
		if err != nil {
			m.setError(err.Error())
			m.stop()
		}
	}()

	return m.status(), nil
}

func (m *relayManagerImpl) stop() rs232Model.RelayStatus {
	m.mu.Lock()
	cancel := m.cancel
	upgradeCancel := m.upgradeCancel
	m.cancel = nil
	m.upgradeCancel = nil
	m.upgradeResponses = nil
	if m.state.device.conn != nil {
		_ = m.state.device.conn.Close()
	}
	m.state.running = false
	m.state.device.connected = false
	if m.state.upgrade.Running {
		completedAt := time.Now()
		m.state.upgrade.Running = false
		m.state.upgrade.CompletedAt = &completedAt
		m.state.upgrade.Stage = "cancelled"
		m.state.upgrade.LastError = "relay stopped"
	}
	status := m.snapshotLocked()
	m.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if upgradeCancel != nil {
		upgradeCancel()
	}
	return status
}

func (m *relayManagerImpl) status() rs232Model.RelayStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.snapshotLocked()
}

func (m *relayManagerImpl) snapshotLocked() rs232Model.RelayStatus {
	frames := append([]rs232Model.RelayFrame(nil), m.state.frames...)
	bytesByDirection := map[string]int64{
		"device_key0":        m.state.bytes["device_key0"],
		"device_mcu_timeout": m.state.bytes["device_mcu_timeout"],
		"device_to_server":   m.state.bytes["device_to_server"],
		"server_to_device":   m.state.bytes["server_to_device"],
	}
	return rs232Model.RelayStatus{
		Running:      m.state.running,
		DeviceListen: m.state.deviceListen,
		StartedAt:    m.state.startedAt,
		Device:       toModelEndpoint(m.state.device),
		Bytes:        bytesByDirection,
		Frames:       frames,
		Upgrade:      m.state.upgrade,
		SavedBin:     m.state.savedBin,
		LastError:    m.state.lastError,
	}
}

func toModelEndpoint(endpoint relayEndpoint) rs232Model.RelayEndpoint {
	return rs232Model.RelayEndpoint{
		Role:      endpoint.role,
		Remote:    endpoint.remote,
		Connected: endpoint.connected,
		Since:     endpoint.since,
	}
}

func (m *relayManagerImpl) setError(message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state.lastError = message
}

func (m *relayManagerImpl) listen(ctx context.Context, role string, addr string, errs chan<- error) {
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		errs <- fmt.Errorf("listen %s %s: %w", role, addr, err)
		return
	}
	defer listener.Close()

	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()

	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			errs <- fmt.Errorf("accept %s: %w", role, err)
			return
		}
		endpoint := m.newEndpoint(role, conn)
		select {
		case m.incoming <- endpoint:
		case <-ctx.Done():
			_ = conn.Close()
			return
		}
	}
}

func (m *relayManagerImpl) newEndpoint(role string, conn net.Conn) relayEndpoint {
	m.mu.Lock()
	m.nextID++
	id := m.nextID
	m.mu.Unlock()
	return relayEndpoint{
		id:        id,
		role:      role,
		conn:      conn,
		remote:    conn.RemoteAddr().String(),
		connected: true,
		since:     time.Now(),
	}
}

func (m *relayManagerImpl) runHub(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			device := m.currentDeviceEndpoint()
			closeEndpoint(device)
			return
		case endpoint := <-m.incoming:
			oldEndpoint := m.replaceDeviceEndpoint(endpoint)
			closeEndpoint(oldEndpoint)
			go m.readEndpoint(ctx, endpoint)
		}
	}
}

func closeEndpoint(endpoint relayEndpoint) {
	if endpoint.conn != nil {
		_ = endpoint.conn.Close()
	}
}

func (m *relayManagerImpl) currentDeviceEndpoint() relayEndpoint {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state.device
}

func (m *relayManagerImpl) replaceDeviceEndpoint(endpoint relayEndpoint) relayEndpoint {
	m.mu.Lock()
	defer m.mu.Unlock()
	old := m.state.device
	m.state.device = endpoint
	return old
}

func (m *relayManagerImpl) markEndpointDisconnected(endpoint relayEndpoint) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if endpoint.role == roleDevice && m.state.device.id == endpoint.id {
		m.state.device.connected = false
		m.state.device.conn = nil
	}
}

func (m *relayManagerImpl) readEndpoint(ctx context.Context, endpoint relayEndpoint) {
	defer func() {
		closeEndpoint(endpoint)
		m.markEndpointDisconnected(endpoint)
	}()

	buf := make([]byte, 4096)
	heartbeatSeen := false
	lastHeartbeat := time.Time{}
	for {
		if ctx.Err() != nil {
			return
		}
		if heartbeatSeen {
			if err := endpoint.conn.SetReadDeadline(lastHeartbeat.Add(heartbeatTimeout(endpoint.role))); err != nil {
				m.setError(err.Error())
				return
			}
		}

		n, err := endpoint.conn.Read(buf)
		if n > 0 {
			packet := append([]byte(nil), buf[:n]...)
			if bytes.Contains(packet, []byte(heartbeatMark)) {
				heartbeatSeen = true
				lastHeartbeat = time.Now()
			}
			if bytes.Contains(packet, []byte(key0Mark)) {
				m.recordFrame("device_key0", []byte(key0Mark))
				m.handleDeviceKey0Marker(endpoint)
			}
			if bytes.Contains(packet, []byte(mcuTimeoutMark)) {
				m.recordFrame("device_mcu_timeout", []byte(mcuTimeoutMark))
				m.signalUpgradeControlMarker([]byte(mcuTimeoutMark))
			}
			packet = filterDeviceMarkers(packet)
			if len(packet) > 0 {
				if m.captureUpgradeResponse(endpoint, packet) {
					continue
				}
				m.recordFrame("device_to_server", packet)
			}
		}
		if err != nil {
			if heartbeatSeen && isTimeout(err) {
				m.setError(endpoint.role + " heartbeat timeout")
			} else if ctx.Err() == nil && !errors.Is(err, io.EOF) && !errors.Is(err, net.ErrClosed) {
				m.setError(err.Error())
			}
			return
		}
	}
}

func heartbeatTimeout(role string) time.Duration {
	return deviceHeartbeatTimeout
}

func isTimeout(err error) bool {
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func (m *relayManagerImpl) captureUpgradeResponse(endpoint relayEndpoint, packet []byte) bool {
	if endpoint.role != roleDevice {
		return false
	}

	m.mu.Lock()
	active := m.state.upgrade.Running &&
		m.state.device.id == endpoint.id &&
		m.upgradeResponses != nil
	ch := m.upgradeResponses
	m.mu.Unlock()

	if !active {
		return false
	}

	m.recordFrame("device_to_server", packet)
	select {
	case ch <- append([]byte(nil), packet...):
	default:
		m.setError("direct upgrade response queue full")
	}
	return true
}

func (m *relayManagerImpl) signalUpgradeControlMarker(marker []byte) {
	m.mu.Lock()
	active := m.state.upgrade.Running && m.upgradeResponses != nil
	ch := m.upgradeResponses
	m.mu.Unlock()

	if !active {
		return
	}

	select {
	case ch <- append([]byte(nil), marker...):
	default:
		m.setError("direct upgrade response queue full")
	}
}

func (m *relayManagerImpl) writeDevicePacket(packet []byte) error {
	m.mu.Lock()
	endpoint := m.state.device
	m.mu.Unlock()

	if !endpoint.connected || endpoint.conn == nil {
		return errors.New("device is not connected")
	}

	m.deviceWriteMu.Lock()
	defer m.deviceWriteMu.Unlock()
	if err := writeFull(endpoint.conn, packet); err != nil {
		m.markEndpointDisconnected(endpoint)
		closeEndpoint(endpoint)
		return err
	}
	m.recordFrame("server_to_device", packet)
	return nil
}

func (m *relayManagerImpl) updateDirectUpgradeStatus(update func(*rs232Model.DirectUpgradeStatus)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	update(&m.state.upgrade)
}

func writeFull(conn net.Conn, packet []byte) error {
	if err := conn.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		return err
	}
	defer conn.SetWriteDeadline(time.Time{})
	for len(packet) > 0 {
		n, err := conn.Write(packet)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		packet = packet[n:]
	}
	return nil
}

func filterDeviceMarkers(packet []byte) []byte {
	packet = bytes.ReplaceAll(packet, []byte(heartbeatMark), nil)
	packet = bytes.ReplaceAll(packet, []byte(key0Mark), nil)
	packet = bytes.ReplaceAll(packet, []byte(mcuTimeoutMark), nil)
	return packet
}

func (m *relayManagerImpl) recordFrame(direction string, packet []byte) {
	preview := packet
	truncated := false
	if len(preview) > framePreviewMax {
		preview = preview[:framePreviewMax]
		truncated = true
	}

	ascii := make([]byte, len(preview))
	for i, b := range preview {
		if b >= 0x20 && b <= 0x7e {
			ascii[i] = b
		} else {
			ascii[i] = '.'
		}
	}

	frame := rs232Model.RelayFrame{
		Time:      time.Now(),
		Direction: direction,
		Length:    len(packet),
		Hex:       strings.ToUpper(hex.EncodeToString(preview)),
		Ascii:     string(ascii),
		Truncated: truncated,
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	m.state.bytes[direction] += int64(len(packet))
	m.state.frames = append([]rs232Model.RelayFrame{frame}, m.state.frames...)
	if len(m.state.frames) > frameKeepMax {
		m.state.frames = m.state.frames[:frameKeepMax]
	}
}
