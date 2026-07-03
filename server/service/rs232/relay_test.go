package rs232

import (
	"bytes"
	"encoding/hex"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	rs232Model "github.com/flipped-aurora/gin-vue-admin/server/model/rs232"
)

func TestBuildPaceV105JumpFrameForP1547(t *testing.T) {
	frame, err := buildPaceV105JumpFrame("P1547V320-31710-1.07-000.bin", 1, '0')
	if err != nil {
		t.Fatalf("build P jump frame: %v", err)
	}

	want := "7E32353031343646463930313635303331333533343337353633333332333032443333463846420D"
	if got := strings.ToUpper(hex.EncodeToString(frame)); got != want {
		t.Fatalf("jump frame hex = %s, want %s", got, want)
	}
}

func TestDeviceReconnectAfterHeartbeatTimeout(t *testing.T) {
	oldTimeout := deviceHeartbeatTimeout
	deviceHeartbeatTimeout = 150 * time.Millisecond
	defer func() { deviceHeartbeatTimeout = oldTimeout }()

	manager := newRelayManager()
	deviceAddr := freeTCPAddr(t)
	_, err := manager.start(rs232Model.RelayConfig{DeviceListen: deviceAddr})
	if err != nil {
		t.Fatalf("start relay: %v", err)
	}
	defer manager.stop()

	device1 := dialTCP(t, deviceAddr)
	defer device1.Close()

	if _, err := device1.Write([]byte(heartbeatMark)); err != nil {
		t.Fatalf("write first heartbeat: %v", err)
	}
	waitFor(t, time.Second, func() bool {
		return !manager.status().Device.Connected && manager.status().LastError == "device heartbeat timeout"
	})

	device2 := dialTCP(t, deviceAddr)
	defer device2.Close()
	waitFor(t, time.Second, func() bool { return manager.status().Device.Connected })
}

func TestKey0StartsSavedDirectUpgradeBin(t *testing.T) {
	withTempWorkingDir(t)

	manager := newRelayManager()
	deviceAddr := freeTCPAddr(t)
	_, err := manager.start(rs232Model.RelayConfig{DeviceListen: deviceAddr})
	if err != nil {
		t.Fatalf("start relay: %v", err)
	}
	defer manager.stop()

	device := dialTCP(t, deviceAddr)
	defer device.Close()

	bin := bytes.Repeat([]byte{0x5a}, 256)
	if _, err := manager.saveDirectUpgradeBin("P1547V320-31710-1.07-000.bin", bin, DirectUpgradeOptions{Address: 1}); err != nil {
		t.Fatalf("save direct bin: %v", err)
	}

	if _, err := device.Write([]byte(key0Mark)); err != nil {
		t.Fatalf("write key0 marker: %v", err)
	}

	want, err := buildPaceV105JumpFrame("P1547V320-31710-1.07-000.bin", 1, '0')
	if err != nil {
		t.Fatalf("build jump frame: %v", err)
	}
	got := readExactly(t, device, len(want))
	if !bytes.Equal(got, want) {
		t.Fatalf("KEY0 auto upgrade first frame = %X, want %X", got, want)
	}
	waitFor(t, time.Second, func() bool { return manager.status().Upgrade.Running })
}

func freeTCPAddr(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen free addr: %v", err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatalf("close free addr listener: %v", err)
	}
	return addr
}

func dialTCP(t *testing.T, addr string) net.Conn {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		conn, err := net.DialTimeout("tcp", addr, 100*time.Millisecond)
		if err == nil {
			return conn
		}
		lastErr = err
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("dial %s: %v", addr, lastErr)
	return nil
}

func readExactly(t *testing.T, conn net.Conn, n int) []byte {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatalf("set read deadline: %v", err)
	}
	buf := make([]byte, n)
	read := 0
	for read < n {
		m, err := conn.Read(buf[read:])
		if err != nil {
			t.Fatalf("read payload: %v", err)
		}
		read += m
	}
	return buf
}

func waitFor(t *testing.T, timeout time.Duration, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func withTempWorkingDir(t *testing.T) {
	t.Helper()
	oldDir, err := os.Getwd()
	if err != nil {
		t.Fatalf("get wd: %v", err)
	}
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatalf("chdir temp: %v", err)
	}
	t.Cleanup(func() {
		if err := os.Chdir(oldDir); err != nil {
			t.Fatalf("restore wd: %v", err)
		}
	})
}
