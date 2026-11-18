package ui

import (
	"context"
	"fmt"
	"log"
	"net"
	"time"

	fyne "fyne.io/fyne/v2"

	"mahsang/internal/core"
	"mahsang/internal/model"
	"mahsang/internal/tun"
)

// connectHysteria2 brings up a Hysteria 2 config system-wide: it starts the
// official client as a local SOCKS5 proxy, then routes the whole OS through
// the TUN into it. The caller has already checked for admin rights, exactly as
// for the Xray path. All UI state is changed on the Fyne goroutine via fyne.Do.
func (a *App) connectHysteria2(target int, c model.Config) {
	a.setBusy(true)
	a.setStatus("Connecting (Hysteria2)…")
	go func() {
		log.Printf("[connect] starting hysteria2 client for %q", c.Name)
		t, err := core.StartTunnelHysteria2(context.Background(), c.Link, socksPort)
		if err != nil {
			log.Printf("[connect] StartTunnelHysteria2 failed: %v", err)
			fyne.Do(func() {
				a.setBusy(false)
				a.setStatus("Connect failed: " + err.Error())
			})
			return
		}

		// Resolve the server's IP(s) before the TUN takes over DNS, so they can
		// be excluded from the tunnel and the client's own packets (QUIC over
		// UDP) do not loop back into it.
		var ips []string
		if host := c.Hysteria2Host; host != "" {
			if addrs, e := net.LookupHost(host); e == nil {
				ips = addrs
				log.Printf("[connect] server %q resolved to %v (excluded from tunnel)", host, ips)
			} else {
				log.Printf("[connect] WARNING: could not resolve server %q: %v — its IP will NOT be excluded, which can cause a routing loop", host, e)
			}
		} else {
			log.Printf("[connect] WARNING: config has no server host; nothing will be excluded from the tunnel")
		}

		if err := tun.Start(fmt.Sprintf("127.0.0.1:%d", t.SocksPort), ips); err != nil {
			log.Printf("[connect] tun.Start failed: %v", err)
			t.Close() // roll back; connect is all-or-nothing (whole system)
			fyne.Do(func() {
				a.setBusy(false)
				a.setStatus("Connect failed (TUN routing): " + err.Error())
			})
			return
		}

		log.Printf("[connect] hysteria2 tunnel up and TUN routing configured for %q", c.Name)
		fyne.Do(func() {
			a.tunnel = t
			a.connected = target
			a.connBtn.SetText("Disconnect")
			a.list.Refresh()
			a.setBusy(false)
			a.setStatus(fmt.Sprintf("Connected (system-wide, Hysteria2) via %s.", c.Name))
			a.watchTunnelDeath(t, c.Name)
		})
	}()
}

// watchTunnelDeath reacts when the process behind t exits. Tunnels that run
// in-process (Xray) have no Done channel and are not watched.
func (a *App) watchTunnelDeath(t *core.Tunnel, name string) {
	done := t.Done()
	if done == nil {
		return
	}
	go func() {
		<-done
		fyne.Do(func() { a.onTunnelDied(t, name) })
	}()
}

// onTunnelDied runs on the Fyne goroutine. If the user disconnected on
// purpose, a.tunnel is no longer t and nothing happens. Otherwise the client
// died on its own while the TUN still routes the whole system into a dead
// proxy, so routing must be restored or the machine loses its connection.
// Like a normal disconnect, it then restarts the Wi-Fi adapter when the user
// ticked that option.
func (a *App) onTunnelDied(t *core.Tunnel, name string) {
	if a.tunnel != t {
		return
	}
	log.Printf("[connect] tunnel process for %q exited unexpectedly; restoring routing", name)
	repair := wifiRepairSupported() &&
		a.fyneApp.Preferences().BoolWithFallback("repair_wifi_after_disconnect", false)

	_ = tun.Stop()
	t.Close()
	a.tunnel = nil
	a.connected = -1
	a.connBtn.SetText("Connect")
	a.list.Refresh()

	const msg = "Disconnected: the Hysteria2 client stopped unexpectedly. Routing was restored"
	if !repair {
		a.setStatus(msg + "; see the log for details.")
		return
	}
	a.setStatus(msg + ". Repairing Wi-Fi...")
	go func() {
		time.Sleep(1 * time.Second)
		err := repairWiFi()
		fyne.Do(func() {
			if err != nil {
				a.setStatus(fmt.Sprintf("%s. Wi-Fi repair failed: %v", msg, err))
			} else {
				a.setStatus(msg + ". Wi-Fi adapter restarted successfully.")
			}
		})
	}()
}
