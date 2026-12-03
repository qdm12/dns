package nameserver

import (
	"fmt"
	"net"
	"net/netip"
	"slices"
)

// SettingsPrivateDNS is the settings of [GetPrivateDNSServers].
// The zero value is valid and results in the default behavior.
type SettingsPrivateDNS struct {
	// PublicCIDRsAsLocal contains public CIDRs to consider as local.
	// A system nameserver contained by one of these CIDRs is selected
	// despite being public.
	PublicCIDRsAsLocal []netip.Prefix
	// ExcludeOwnAddresses removes the selected nameservers which are
	// addresses assigned to the network interfaces of this program's
	// network namespace.
	ExcludeOwnAddresses bool
}

// GetPrivateDNSServers returns the system nameservers usable as local
// resolvers, read from the operating system configuration.
// A nameserver is selected when it is private (RFC 1918 or unique local),
// when it is a loopback address, or when it is contained by one of the
// settings.PublicCIDRsAsLocal CIDRs. Loopback addresses are selected because
// the Docker embedded DNS server (127.0.0.11) is not a private address and is
// only reachable through the loopback interface.
//
// Note that a loopback (or any other selected) address can belong to this
// program itself, in which case using it as a local resolver forwards requests
// back to the program. Set settings.ExcludeOwnAddresses to true to remove such
// nameservers; the Docker embedded DNS server is not an interface address and
// is therefore never removed by this setting.
//
// It returns an error if the system nameservers cannot be read, or if
// settings.ExcludeOwnAddresses is enabled and the network interface addresses
// cannot be listed.
func GetPrivateDNSServers(settings SettingsPrivateDNS) (nameservers []netip.Addr, err error) {
	return getPrivateDNSServers(GetDNSServers, net.InterfaceAddrs, settings)
}

func getPrivateDNSServers(getDNSServers func() (nameservers []netip.Addr, err error),
	getInterfaceAddrs func() (interfaceAddrs []net.Addr, err error),
	settings SettingsPrivateDNS,
) (nameservers []netip.Addr, err error) {
	allNameservers, err := getDNSServers()
	if err != nil {
		return nil, fmt.Errorf("getting system nameservers: %w", err)
	}

	var ownAddresses []netip.Addr
	if settings.ExcludeOwnAddresses {
		interfaceAddrs, err := getInterfaceAddrs()
		if err != nil {
			return nil, fmt.Errorf("listing interface addresses: %w", err)
		}
		ownAddresses = interfaceAddrsToAddresses(interfaceAddrs)
	}

	nameservers = make([]netip.Addr, 0, len(allNameservers))
	for _, server := range allNameservers {
		if settings.ExcludeOwnAddresses && slices.Contains(ownAddresses, server.Unmap()) {
			continue
		}
		if server.IsPrivate() || server.IsLoopback() ||
			addrContainedByAnyPrefix(server, settings.PublicCIDRsAsLocal) {
			nameservers = append(nameservers, server)
		}
	}
	return nameservers, nil
}

// interfaceAddrsToAddresses converts the addresses of network interfaces, as
// returned by [net.InterfaceAddrs], into IP addresses. Entries which are not
// IP networks are ignored, and IPv4-mapped IPv6 addresses are unmapped.
func interfaceAddrsToAddresses(interfaceAddrs []net.Addr) (addresses []netip.Addr) {
	addresses = make([]netip.Addr, 0, len(interfaceAddrs))
	for _, interfaceAddr := range interfaceAddrs {
		ipNetwork, ok := interfaceAddr.(*net.IPNet)
		if !ok {
			continue
		}

		address, ok := netip.AddrFromSlice(ipNetwork.IP)
		if !ok {
			continue
		}

		addresses = append(addresses, address.Unmap())
	}
	return addresses
}

func addrContainedByAnyPrefix(address netip.Addr, prefixes []netip.Prefix) bool {
	for _, prefix := range prefixes {
		if prefix.Contains(address) {
			return true
		}
	}

	return false
}
