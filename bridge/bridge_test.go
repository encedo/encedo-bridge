package bridge

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"golang.zx2c4.com/wireguard/conn"
	"golang.zx2c4.com/wireguard/device"
	"golang.zx2c4.com/wireguard/tun/netstack"
)

func newKey(t *testing.T) (priv, pub []byte) {
	k, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return k.Bytes(), k.PublicKey().Bytes()
}

func freeUDPPort(t *testing.T) int {
	c, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

// A stand-in gateway on this machine reaches a stand-in PPA through the bridge, over a real tunnel;
// when the PPA goes away the bridge takes the tunnel down, and brings it back when the PPA returns.
func TestBridgePassesConnections(t *testing.T) {
	probeEvery = 200 * time.Millisecond
	ppa, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ppa.Addr().(*net.TCPAddr).Port
	serve := func(ln net.Listener) *http.Server {
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "PPA says hello") })}
		go srv.Serve(ln)
		return srv
	}
	srv := serve(ppa)

	gwPriv, gwPub := newKey(t)
	brPriv, brPub := newKey(t)
	gwPort := freeUDPPort(t)

	tun, gwNet, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr("10.255.0.1")}, nil, mtu)
	if err != nil {
		t.Fatal(err)
	}
	gw := device.NewDevice(tun, conn.NewStdNetBind(), device.NewLogger(device.LogLevelError, "gateway: "))
	defer gw.Close()
	if err := gw.IpcSet(fmt.Sprintf("private_key=%s\nlisten_port=%d\npublic_key=%s\nallowed_ip=10.255.0.2/32\n",
		hex.EncodeToString(gwPriv), gwPort, hex.EncodeToString(brPub))); err != nil {
		t.Fatal(err)
	}
	if err := gw.Up(); err != nil {
		t.Fatal(err)
	}

	cfg := &Config{
		PrivateKey:       base64.StdEncoding.EncodeToString(brPriv),
		Address:          "10.255.0.2",
		GatewayPublicKey: base64.StdEncoding.EncodeToString(gwPub),
		GatewayEndpoint:  fmt.Sprintf("127.0.0.1:%d", gwPort),
		GatewayAddress:   "10.255.0.1",
		Keepalive:        1,
		Target:           "127.0.0.1",
		Ports:            []int{port},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	states := make(chan State, 16)
	var stats Stats
	go func() {
		done <- Run(ctx, cfg, Options{OnState: func(s State) { states <- s }, Stats: &stats, Logf: t.Logf})
	}()

	get := func() (string, error) {
		client := &http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{DialContext: gwNet.DialContext, DisableKeepAlives: true}}
		resp, err := client.Get(fmt.Sprintf("http://10.255.0.2:%d/", port))
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return string(b), err
	}
	waitFor := func(what string, limit time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(300 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("did not happen in %s: %s", limit, what)
	}

	waitFor("the PPA answers through the tunnel", 15*time.Second, func() bool { b, err := get(); return err == nil && b == "PPA says hello" })

	srv.Close()
	// Tunnel down means silence (a timeout), not a quick refusal passed back by a bridge that is still up.
	waitFor("the tunnel is down once the PPA is gone", 30*time.Second, func() bool {
		_, err := get()
		var ne net.Error
		return errors.As(err, &ne) && ne.Timeout()
	})

	ppa2, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	srv2 := serve(ppa2)
	defer srv2.Close()
	waitFor("the PPA answers again after it came back", 25*time.Second, func() bool { b, err := get(); return err == nil && b == "PPA says hello" })

	if stats.Total.Load() == 0 {
		t.Fatal("no connection was counted")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the bridge did not stop")
	}
	// connected, waiting (PPA gone), connected again, stopped
	close(states)
	var got []State
	for s := range states {
		got = append(got, s)
	}
	want := []State{Connected, Waiting, Connected, Stopped}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("states: got %v, want %v", got, want)
	}
}
