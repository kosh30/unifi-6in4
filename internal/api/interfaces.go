package api

import (
	"net"
	"net/http"
	"sort"
	"strings"
)

// LANInterface is a router bridge that can carry an IPv6 LAN network.
type LANInterface struct {
	Name string `json:"name"`
	IPv4 string `json:"ipv4"`
}

type bridgeCandidate struct {
	Name  string
	Up    bool
	Addrs []net.Addr
}

// lanBridges keeps the bridges that are up and have an IPv4 address: on UniFi these are the
// LAN/VLAN networks (br0, br2, ...); WAN, VPN and honeypot interfaces are not bridges.
func lanBridges(candidates []bridgeCandidate) []LANInterface {
	result := []LANInterface{}
	for _, candidate := range candidates {
		if !candidate.Up || !strings.HasPrefix(candidate.Name, "br") {
			continue
		}
		for _, addr := range candidate.Addrs {
			if network, ok := addr.(*net.IPNet); ok && network.IP.To4() != nil {
				result = append(result, LANInterface{Name: candidate.Name, IPv4: network.String()})
				break
			}
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result
}

func systemLANInterfaces() ([]LANInterface, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	candidates := make([]bridgeCandidate, 0, len(interfaces))
	for _, iface := range interfaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		candidates = append(candidates, bridgeCandidate{Name: iface.Name, Up: iface.Flags&net.FlagUp != 0, Addrs: addrs})
	}
	return lanBridges(candidates), nil
}

// HandleGetInterfaces lists the LAN bridges so the UI can prefill a network's interface.
func (h *Handler) HandleGetInterfaces(w http.ResponseWriter, r *http.Request) {
	interfaces, err := systemLANInterfaces()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, interfaces)
}
