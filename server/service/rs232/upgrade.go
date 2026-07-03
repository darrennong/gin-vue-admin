package rs232

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	rs232Model "github.com/flipped-aurora/gin-vue-admin/server/model/rs232"
)

const (
	bmsCmdRequestMCU = 0x61
	bmsCmdFileInfo   = 0x62
	bmsCmdDataChunk  = 0x63
	bmsCmdFinish     = 0x64

	bmsDataChunkSize       = 128
	maxDirectUpgradeBIN    = 16 * 1024 * 1024
	directUpgradeQueueSize = 128
	mcuHandshakeFallback   = 45 * time.Second
	paceV105PreludeDelay   = 2200 * time.Millisecond
	paceV105FFDelay        = 10 * time.Millisecond

	savedDirectUpgradeDir      = "uploads/rs232-upgrade"
	savedDirectUpgradeBinFile  = "latest.bin"
	savedDirectUpgradeMetaFile = "latest.json"
)

var (
	errBMSAckTimeout             = errors.New("wait BMS ack timeout")
	errDeviceMCUHandshakeTimeout = errors.New("device MCU handshake timeout")
)

type DirectUpgradeOptions struct {
	Address byte
}

type directUpgradeProtocol struct {
	Name            string
	Address         byte
	PaceV105Prelude bool
	PaceKind        byte
	Send140FF       bool
}

type savedDirectUpgradeMeta struct {
	FileName string    `json:"fileName"`
	Size     int       `json:"size"`
	Protocol string    `json:"protocol"`
	Address  int       `json:"address"`
	SavedAt  time.Time `json:"savedAt"`
}

func (s *RelayService) StartDirectUpgrade(fileName string, bin []byte, options DirectUpgradeOptions) (rs232Model.RelayStatus, error) {
	return relayManager.startDirectUpgrade(fileName, bin, options)
}

func (s *RelayService) SaveDirectUpgradeBin(fileName string, bin []byte, options DirectUpgradeOptions) (rs232Model.RelayStatus, error) {
	return relayManager.saveDirectUpgradeBin(fileName, bin, options)
}

func (s *RelayService) CancelDirectUpgrade() rs232Model.RelayStatus {
	return relayManager.cancelDirectUpgrade("cancelled by user")
}

func (m *relayManagerImpl) saveDirectUpgradeBin(fileName string, bin []byte, options DirectUpgradeOptions) (rs232Model.RelayStatus, error) {
	if len(bin) == 0 {
		return m.status(), errors.New("empty bin file")
	}
	if len(bin) > maxDirectUpgradeBIN {
		return m.status(), fmt.Errorf("bin file too large: %d bytes", len(bin))
	}

	safeName := filepath.Base(strings.ReplaceAll(strings.TrimSpace(fileName), "\\", "/"))
	if safeName == "." || safeName == string(filepath.Separator) || safeName == "" {
		return m.status(), errors.New("invalid bin filename")
	}
	if !strings.HasSuffix(strings.ToLower(safeName), ".bin") {
		return m.status(), errors.New("only .bin files are supported")
	}

	protocol := classifyDirectUpgradeProtocol(safeName, options)
	meta := savedDirectUpgradeMeta{
		FileName: safeName,
		Size:     len(bin),
		Protocol: protocol.Name,
		Address:  int(options.Address),
		SavedAt:  time.Now(),
	}

	if err := os.MkdirAll(savedDirectUpgradePath(), 0o755); err != nil {
		return m.status(), err
	}
	binPath := savedDirectUpgradeBinPath()
	tmpBinPath := binPath + ".tmp"
	if err := os.WriteFile(tmpBinPath, bin, 0o600); err != nil {
		return m.status(), err
	}
	if err := os.Rename(tmpBinPath, binPath); err != nil {
		_ = os.Remove(tmpBinPath)
		return m.status(), err
	}

	metaData, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return m.status(), err
	}
	metaPath := savedDirectUpgradeMetaPath()
	tmpMetaPath := metaPath + ".tmp"
	if err := os.WriteFile(tmpMetaPath, metaData, 0o600); err != nil {
		return m.status(), err
	}
	if err := os.Rename(tmpMetaPath, metaPath); err != nil {
		_ = os.Remove(tmpMetaPath)
		return m.status(), err
	}

	m.mu.Lock()
	m.state.savedBin = savedMetaToStatus(meta, true)
	m.state.lastError = ""
	status := m.snapshotLocked()
	m.mu.Unlock()
	return status, nil
}

func (m *relayManagerImpl) handleDeviceKey0Marker(endpoint relayEndpoint) {
	if err := m.startSavedDirectUpgradeFromKey0(endpoint); err != nil {
		m.setError("KEY0 auto upgrade: " + err.Error())
	}
}

func (m *relayManagerImpl) startSavedDirectUpgradeFromKey0(endpoint relayEndpoint) error {
	m.mu.Lock()
	if m.state.upgrade.Running {
		m.mu.Unlock()
		return errors.New("direct upgrade is already running")
	}
	if m.state.device.id != endpoint.id || !m.state.device.connected || m.state.device.conn == nil {
		m.mu.Unlock()
		return errors.New("device connection is no longer current")
	}
	saved := m.state.savedBin
	m.mu.Unlock()

	if !saved.Ready {
		return errors.New("no saved bin on server")
	}
	if saved.Address < 0 || saved.Address > 255 {
		return fmt.Errorf("saved address is out of range: %d", saved.Address)
	}

	bin, err := os.ReadFile(savedDirectUpgradeBinPath())
	if err != nil {
		return err
	}
	if len(bin) == 0 {
		return errors.New("saved bin file is empty")
	}
	if len(bin) > maxDirectUpgradeBIN {
		return fmt.Errorf("saved bin file too large: %d bytes", len(bin))
	}

	_, err = m.startDirectUpgrade(saved.FileName, bin, DirectUpgradeOptions{Address: byte(saved.Address)})
	return err
}

func (m *relayManagerImpl) startDirectUpgrade(fileName string, bin []byte, options DirectUpgradeOptions) (rs232Model.RelayStatus, error) {
	if len(bin) == 0 {
		return m.status(), errors.New("empty bin file")
	}
	if len(bin) > maxDirectUpgradeBIN {
		return m.status(), fmt.Errorf("bin file too large: %d bytes", len(bin))
	}

	protocol := classifyDirectUpgradeProtocol(fileName, options)

	m.mu.Lock()
	if !m.state.running {
		status := m.snapshotLocked()
		m.mu.Unlock()
		return status, errors.New("rs232 relay is not running")
	}
	if !m.state.device.connected || m.state.device.conn == nil {
		status := m.snapshotLocked()
		m.mu.Unlock()
		return status, errors.New("device is not connected on tcp 4001")
	}
	if m.state.upgrade.Running {
		status := m.snapshotLocked()
		m.mu.Unlock()
		return status, errors.New("direct upgrade is already running")
	}

	startedAt := time.Now()
	ctx, cancel := context.WithCancel(context.Background())
	m.upgradeCancel = cancel
	m.upgradeResponses = make(chan []byte, directUpgradeQueueSize)
	m.state.upgrade = rs232Model.DirectUpgradeStatus{
		Running:      true,
		FileName:     fileName,
		Size:         len(bin),
		Protocol:     protocol.Name,
		Address:      int(protocol.Address),
		Stage:        "starting",
		Progress:     0,
		TotalPackets: (len(bin) + bmsDataChunkSize - 1) / bmsDataChunkSize,
		StartedAt:    &startedAt,
	}
	status := m.snapshotLocked()
	m.mu.Unlock()

	binCopy := append([]byte(nil), bin...)
	go m.runDirectUpgrade(ctx, fileName, binCopy, protocol)
	return status, nil
}

func (m *relayManagerImpl) cancelDirectUpgrade(reason string) rs232Model.RelayStatus {
	m.mu.Lock()
	cancel := m.upgradeCancel
	m.upgradeCancel = nil
	m.upgradeResponses = nil
	if m.state.upgrade.Running {
		completedAt := time.Now()
		m.state.upgrade.Running = false
		m.state.upgrade.Stage = "cancelled"
		m.state.upgrade.CompletedAt = &completedAt
		m.state.upgrade.LastError = reason
	}
	status := m.snapshotLocked()
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	return status
}

func (m *relayManagerImpl) runDirectUpgrade(ctx context.Context, fileName string, bin []byte, protocol directUpgradeProtocol) {
	err := m.executeDirectUpgrade(ctx, fileName, bin, protocol)
	completedAt := time.Now()

	m.mu.Lock()
	cancel := m.upgradeCancel
	m.upgradeCancel = nil
	m.upgradeResponses = nil
	m.state.upgrade.Running = false
	m.state.upgrade.CompletedAt = &completedAt
	if err != nil {
		m.state.upgrade.Stage = "failed"
		m.state.upgrade.LastError = err.Error()
		m.state.lastError = err.Error()
	} else {
		m.state.upgrade.Stage = "completed"
		m.state.upgrade.Progress = 100
		m.state.upgrade.LastError = ""
	}
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
}

func (m *relayManagerImpl) executeDirectUpgrade(ctx context.Context, fileName string, bin []byte, protocol directUpgradeProtocol) error {
	if protocol.PaceV105Prelude {
		m.updateDirectUpgradeStatus(func(status *rs232Model.DirectUpgradeStatus) {
			status.Stage = "send_jump_prelude"
		})
		frame, err := buildPaceV105JumpFrame(fileName, protocol.Address, protocol.PaceKind)
		if err != nil {
			return err
		}
		if err := m.writeDevicePacket(frame); err != nil {
			return fmt.Errorf("send jump prelude failed: %w", err)
		}
		if err := sleepWithContext(ctx, paceV105PreludeDelay); err != nil {
			return err
		}

		if protocol.Send140FF {
			m.updateDirectUpgradeStatus(func(status *rs232Model.DirectUpgradeStatus) {
				status.Stage = "send_ff_prelude"
			})
			if err := m.writeDevicePacket(bytes.Repeat([]byte{0xff}, 140)); err != nil {
				return fmt.Errorf("send 140 FF prelude failed: %w", err)
			}
			if err := sleepWithContext(ctx, paceV105FFDelay); err != nil {
				return err
			}
		}
	}

	m.updateDirectUpgradeStatus(func(status *rs232Model.DirectUpgradeStatus) {
		status.Stage = "request_mcu_upgrade"
	})
	if err := m.sendBMSCommandAndWait(ctx, bmsCmdRequestMCU, nil, mcuHandshakeFallback, 0); err != nil {
		return fmt.Errorf("request MCU upgrade failed: %w", err)
	}

	m.updateDirectUpgradeStatus(func(status *rs232Model.DirectUpgradeStatus) {
		status.Stage = "send_file_info"
	})
	fileInfo := []byte{
		byte(len(bin) >> 24),
		byte(len(bin) >> 16),
		byte(len(bin) >> 8),
		byte(len(bin)),
	}
	if err := m.sendBMSCommandAndWait(ctx, bmsCmdFileInfo, fileInfo, 5*time.Second, 1); err != nil {
		return fmt.Errorf("send file info failed: %w", err)
	}

	totalPackets := (len(bin) + bmsDataChunkSize - 1) / bmsDataChunkSize
	for offset, packetIndex := 0, 0; offset < len(bin); packetIndex++ {
		end := offset + bmsDataChunkSize
		if end > len(bin) {
			end = len(bin)
		}

		payload := make([]byte, 4+end-offset)
		payload[0] = byte(offset >> 24)
		payload[1] = byte(offset >> 16)
		payload[2] = byte(offset >> 8)
		payload[3] = byte(offset)
		copy(payload[4:], bin[offset:end])

		m.updateDirectUpgradeStatus(func(status *rs232Model.DirectUpgradeStatus) {
			status.Stage = "send_data"
			status.SentPackets = packetIndex
			status.SentBytes = offset
			status.TotalPackets = totalPackets
			if len(bin) > 0 {
				status.Progress = offset * 100 / len(bin)
			}
		})

		timeout := 20 * time.Second
		if offset == 0 {
			timeout = 15 * time.Second
		}
		if err := m.sendBMSCommandAndWait(ctx, bmsCmdDataChunk, payload, timeout, 2); err != nil {
			return fmt.Errorf("send data offset %d failed: %w", offset, err)
		}

		offset = end
		m.updateDirectUpgradeStatus(func(status *rs232Model.DirectUpgradeStatus) {
			status.SentPackets = packetIndex + 1
			status.SentBytes = offset
			if len(bin) > 0 {
				status.Progress = offset * 100 / len(bin)
			}
		})
	}

	m.updateDirectUpgradeStatus(func(status *rs232Model.DirectUpgradeStatus) {
		status.Stage = "finish"
	})
	if err := m.sendBMSCommandAndWait(ctx, bmsCmdFinish, nil, 5*time.Second, 3); err != nil {
		return fmt.Errorf("finish upgrade failed: %w", err)
	}
	return nil
}

func (m *relayManagerImpl) sendBMSCommandAndWait(ctx context.Context, cmd byte, data []byte, timeout time.Duration, retries int) error {
	frame := buildBMSFrame(cmd, data)
	var lastErr error

	for attempt := 0; attempt <= retries; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := m.writeDevicePacket(frame); err != nil {
			return err
		}
		responseFrame, err := m.waitBMSAck(ctx, cmd, timeout)
		if err == nil {
			m.rememberUpgradeResponse(responseFrame)
			return nil
		}
		lastErr = err
		if !errors.Is(err, errBMSAckTimeout) {
			return err
		}
	}
	return lastErr
}

func (m *relayManagerImpl) waitBMSAck(ctx context.Context, cmd byte, timeout time.Duration) ([]byte, error) {
	m.mu.Lock()
	ch := m.upgradeResponses
	m.mu.Unlock()
	if ch == nil {
		return nil, errors.New("direct upgrade response channel is not active")
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	var buffer []byte
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-timer.C:
			return nil, errBMSAckTimeout
		case packet := <-ch:
			if cmd == bmsCmdRequestMCU && bytes.Contains(packet, []byte(mcuTimeoutMark)) {
				return nil, errDeviceMCUHandshakeTimeout
			}
			buffer = append(buffer, packet...)
			for {
				frame, ok := popBMSFrame(&buffer)
				if !ok {
					break
				}
				m.rememberUpgradeResponse(frame)
				if len(frame) >= 5 && frame[2] == cmd {
					if err := validateBMSSuccess(frame); err != nil {
						return frame, err
					}
					return frame, nil
				}
			}
		}
	}
}

func (m *relayManagerImpl) rememberUpgradeResponse(frame []byte) {
	m.updateDirectUpgradeStatus(func(status *rs232Model.DirectUpgradeStatus) {
		status.LastResponse = strings.ToUpper(hex.EncodeToString(frame))
	})
}

func classifyDirectUpgradeProtocol(fileName string, options DirectUpgradeOptions) directUpgradeProtocol {
	stem := directUpgradeFileStem(fileName)
	protocol := directUpgradeProtocol{
		Name:    "common-aa55",
		Address: options.Address,
	}
	if stem == "" {
		return protocol
	}

	switch stem[0] {
	case 'P':
		protocol.Name = "pace-v105-p"
		protocol.PaceV105Prelude = true
		protocol.PaceKind = '0'
		protocol.Send140FF = true
	case 'R':
		protocol.Name = "pace-v105-r"
		protocol.PaceV105Prelude = true
		protocol.PaceKind = '1'
	}
	return protocol
}

func directUpgradeFileStem(fileName string) string {
	normalized := strings.ReplaceAll(strings.TrimSpace(fileName), "\\", "/")
	stem := path.Base(normalized)
	if ext := path.Ext(stem); ext != "" {
		stem = strings.TrimSuffix(stem, ext)
	}
	return strings.ToUpper(stem)
}

func buildPaceV105JumpFrame(fileName string, address byte, paceKind byte) ([]byte, error) {
	stem := directUpgradeFileStem(fileName)
	if len(stem) < 11 {
		return nil, fmt.Errorf("bin filename %q is too short for P/R jump prelude", fileName)
	}
	if paceKind != '0' && paceKind != '1' {
		return nil, fmt.Errorf("unsupported P/R jump prelude type %q", paceKind)
	}

	nameStart10Hex := strings.ToUpper(hex.EncodeToString([]byte(stem[1:11])))
	body := []byte(fmt.Sprintf("25%02X46FF90165%c%s", address, paceKind, nameStart10Hex))
	frame := make([]byte, 0, len(body)+6)
	frame = append(frame, 0x7e)
	frame = append(frame, body...)
	frame = append(frame, paceASCIIChecksum(body)...)
	frame = append(frame, 0x0d)
	return frame, nil
}

func paceASCIIChecksum(body []byte) []byte {
	var sum uint32
	for _, b := range body {
		sum += uint32(b)
	}
	value := uint16(^uint16(sum%65536) + 1)
	return []byte(strings.ToUpper(fmt.Sprintf("%02X", value)))
}

func sleepWithContext(ctx context.Context, duration time.Duration) error {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func buildBMSFrame(cmd byte, data []byte) []byte {
	frame := make([]byte, 0, len(data)+5)
	frame = append(frame, 0xaa, 0x55, cmd, byte(len(data)))
	frame = append(frame, data...)
	var chk byte
	for _, b := range frame {
		chk ^= b
	}
	frame = append(frame, chk)
	return frame
}

func popBMSFrame(buffer *[]byte) ([]byte, bool) {
	for {
		buf := *buffer
		if len(buf) < 5 {
			return nil, false
		}

		idx := bytes.Index(buf, []byte{0xaa, 0x55})
		if idx < 0 {
			if buf[len(buf)-1] == 0xaa {
				*buffer = buf[len(buf)-1:]
			} else {
				*buffer = nil
			}
			return nil, false
		}
		if idx > 0 {
			buf = buf[idx:]
			*buffer = buf
		}

		frameLen := int(buf[3]) + 5
		if len(buf) < frameLen {
			return nil, false
		}

		frame := append([]byte(nil), buf[:frameLen]...)
		*buffer = buf[frameLen:]
		if bmsChecksumOK(frame) {
			return frame, true
		}

		*buffer = buf[1:]
	}
}

func bmsChecksumOK(frame []byte) bool {
	if len(frame) < 5 {
		return false
	}
	var chk byte
	for _, b := range frame[:len(frame)-1] {
		chk ^= b
	}
	return chk == frame[len(frame)-1]
}

func validateBMSSuccess(frame []byte) error {
	dataLen := int(frame[3])
	if dataLen == 0 {
		return errors.New("BMS response has empty DataContent")
	}

	code := frame[4+dataLen-1]
	if code == 0x00 {
		return nil
	}
	return fmt.Errorf("BMS returned error 0x%02X: %s", code, bmsErrorText(code))
}

func bmsErrorText(code byte) string {
	switch code {
	case 0x01:
		return "checksum error"
	case 0x02:
		return "write flash error"
	case 0x03:
		return "flash address error"
	case 0x04:
		return "upgrade failed"
	case 0x09:
		return "bin file error"
	default:
		return "unknown error"
	}
}

func savedDirectUpgradePath() string {
	return savedDirectUpgradeDir
}

func savedDirectUpgradeBinPath() string {
	return filepath.Join(savedDirectUpgradePath(), savedDirectUpgradeBinFile)
}

func savedDirectUpgradeMetaPath() string {
	return filepath.Join(savedDirectUpgradePath(), savedDirectUpgradeMetaFile)
}

func loadSavedDirectUpgradeBinStatus() rs232Model.SavedUpgradeBin {
	metaData, err := os.ReadFile(savedDirectUpgradeMetaPath())
	if err != nil {
		return rs232Model.SavedUpgradeBin{}
	}

	var meta savedDirectUpgradeMeta
	if err := json.Unmarshal(metaData, &meta); err != nil {
		return rs232Model.SavedUpgradeBin{}
	}
	info, err := os.Stat(savedDirectUpgradeBinPath())
	if err != nil || info.IsDir() || info.Size() <= 0 {
		return rs232Model.SavedUpgradeBin{}
	}
	if meta.Size <= 0 || int64(meta.Size) != info.Size() {
		meta.Size = int(info.Size())
	}
	return savedMetaToStatus(meta, true)
}

func savedMetaToStatus(meta savedDirectUpgradeMeta, ready bool) rs232Model.SavedUpgradeBin {
	savedAt := meta.SavedAt
	return rs232Model.SavedUpgradeBin{
		Ready:    ready,
		FileName: meta.FileName,
		Size:     meta.Size,
		Protocol: meta.Protocol,
		Address:  meta.Address,
		SavedAt:  &savedAt,
	}
}
