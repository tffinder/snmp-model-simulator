//go:build fleet

package agent

import (
	"fmt"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"
	"github.com/tffinder/snmp-model-simulator/internal/config"
)

// This opt-in acceptance check needs room for 1,000 sockets. Let the OS
// choose free loopback ports and only query our own successfully bound fleet.
func TestLocalFleet(t *testing.T) {
	for _, count := range []int{100, 500, 1000} {
		t.Run(fmt.Sprintf("devices_%d", count), func(t *testing.T) {
			c, err := config.Generate(count, 1161, "127.0.0.1")
			if err != nil {
				t.Fatal(err)
			}
			reservations := make([]*net.UDPConn, 0, count)
			ports := make([]uint16, count)
			for i := range c.Devices {
				a, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
				if err != nil {
					for _, l := range reservations {
						l.Close()
					}
					t.Fatal(err)
				}
				reservations = append(reservations, a)
				c.Devices[i].Listen = a.LocalAddr().String()
				ports[i] = uint16(a.LocalAddr().(*net.UDPAddr).Port)
			}
			for _, l := range reservations {
				l.Close()
			}
			m, err := New(c, "")
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			for pass := 1; pass <= 2; pass++ {
				start := time.Now()
				var wg sync.WaitGroup
				workers := make(chan struct{}, 24)
				for i, port := range ports {
					workers <- struct{}{}
					wg.Add(1)
					go func() {
						defer wg.Done()
						defer func() { <-workers }()
						client := &gosnmp.GoSNMP{Target: "127.0.0.1", Port: port, Version: gosnmp.Version2c, Community: "public", Timeout: 2 * time.Second, Retries: 0}
						if err := client.Connect(); err != nil {
							t.Error(err)
							return
						}
						defer client.Conn.Close()
						rows, err := client.WalkAll(".1.3.6.1.2.1.1")
						if err != nil || len(rows) != 7 || rows[4].Name != ".1.3.6.1.2.1.1.5.0" || string(rows[4].Value.([]byte)) != c.Devices[i].Name {
							t.Errorf("%s port %d: system walk mismatch (%d rows, %v)", c.Devices[i].ID, port, len(rows), err)
						}
					}()
				}
				wg.Wait()
				elapsed := time.Since(start)
				var requests, failures uint64
				for _, r := range m.Status() {
					requests += r.Requests
					failures += r.Errors + r.Dropped
				}
				t.Logf("pass %d: elapsed %v, cumulative requests=%d errors+dropped=%d", pass, elapsed, requests, failures)
				if failures != 0 || int(requests) != count*pass*8 {
					t.Fatal("unexpected request accounting")
				}
			}
		})
	}
}
