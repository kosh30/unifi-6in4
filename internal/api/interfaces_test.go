package api

import (
	"net"
	"testing"
)

func TestLANBridgesKeepsUpBridgesWithIPv4(t *testing.T) {
	ipv4 := func(cidr string) net.Addr {
		ip, network, _ := net.ParseCIDR(cidr)
		network.IP = ip
		return network
	}
	candidates := []bridgeCandidate{
		{Name: "br3", Up: true, Addrs: []net.Addr{ipv4("fe80::1/64"), ipv4("192.168.74.1/24")}},
		{Name: "br0", Up: true, Addrs: []net.Addr{ipv4("192.168.94.1/24")}},
		{Name: "br9", Up: false, Addrs: []net.Addr{ipv4("10.9.0.1/24")}},
		{Name: "br5", Up: true, Addrs: []net.Addr{ipv4("fe80::5/64")}},
		{Name: "eth4", Up: true, Addrs: []net.Addr{ipv4("212.17.72.217/24")}},
		{Name: "honeypot0", Up: true, Addrs: []net.Addr{ipv4("192.168.94.2/32")}},
	}
	got := lanBridges(candidates)
	want := []LANInterface{{Name: "br0", IPv4: "192.168.94.1/24"}, {Name: "br3", IPv4: "192.168.74.1/24"}}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("lanBridges() = %+v, want %+v", got, want)
	}
}
