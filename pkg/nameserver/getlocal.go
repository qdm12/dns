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
	// ExcludeOwnIPv4Addresses removes the selected nameservers which are IPv4
	// addresses assigned to the network interfaces of this program's network
	// namespace. It defaults to false.
	ExcludeOwnIPv4Addresses bool
	// ExcludeOwnIPv6Addresses removes the selected nameservers which are IPv6
	// addresses assigned to the network interfaces of this program's network
	// namespace. It defaults to false.
	ExcludeOwnIPv6Addresses bool
	// ExcludeAddresses removes the selected nameservers matching one of the
	// given addresses.
	ExcludeAddresses []netip.Addr
}

// GetPrivateDNSServers returns the system nameservers usable as local
// resolvers, read from the operating system configuration.
// A nameserver is selected when it is private (RFC 1918 or unique local),
// when it is a loopback address, or when it is contained by one of the
// [SettingsPrivateDNS.PublicCIDRsAsLocal] CIDRs. Loopback addresses are selected because
// the Docker embedded DNS server (127.0.0.11) is not a private address and is
// only reachable through the loopback interface.
//
// A selected nameserver can be an address of this program itself, in which
// case using it as a local resolver forwards the request back to this program.
// This happens when this program answers DNS requests on port 53, which is the
// port local requests are forwarded to. To remove such nameservers:
//   - set [SettingsPrivateDNS.ExcludeOwnIPv4Addresses] and/or
//     [SettingsPrivateDNS.ExcludeOwnIPv6Addresses] when this program listens on
//     the wildcard IPv4 address 0.0.0.0 and/or the wildcard IPv6 address :: of
//     port 53, since any of its own addresses of the corresponding family answers
//     on that port;
//   - set [SettingsPrivateDNS.ExcludeAddresses] when this program listens on one or more
//     specific addresses of port 53.
//
// The Docker embedded DNS server (127.0.0.11) is not an interface address, and
// is therefore never removed by these settings.
//
// It returns an error if the system nameservers cannot be read.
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

	excludedAddresses, err := addressesToExclude(getInterfaceAddrs, settings)
	if err != nil {
		return nil, fmt.Errorf("determining addresses to exclude: %w", err)
	}

	nameservers = make([]netip.Addr, 0, len(allNameservers))
	for _, server := range allNameservers {
		if slices.Contains(excludedAddresses, server.Unmap()) {
			continue
		}
		if server.IsPrivate() || server.IsLoopback() ||
			addrContainedByAnyPrefix(server, settings.PublicCIDRsAsLocal) {
			nameservers = append(nameservers, server)
		}
	}
	return nameservers, nil
}

func addressesToExclude(getInterfaceAddrs func() (interfaceAddrs []net.Addr, err error),
	settings SettingsPrivateDNS,
) (addresses []netip.Addr, err error) {
	if settings.ExcludeOwnIPv4Addresses || settings.ExcludeOwnIPv6Addresses {
		interfaceAddrs, err := getInterfaceAddrs()
		if err != nil {
			return nil, fmt.Errorf("listing interface addresses: %w", err)
		}
		addresses = interfaceAddrsToAddresses(interfaceAddrs,
			settings.ExcludeOwnIPv4Addresses, settings.ExcludeOwnIPv6Addresses)
	}

	for _, address := range settings.ExcludeAddresses {
		addresses = append(addresses, address.Unmap())
	}

	return addresses, nil
}

func interfaceAddrsToAddresses(interfaceAddrs []net.Addr,
	ipv4, ipv6 bool,
) (addresses []netip.Addr) {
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
		address = address.Unmap()

		if (!ipv4 && address.Is4()) || (!ipv6 && address.Is6()) {
			continue
		}

		addresses = append(addresses, address)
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
