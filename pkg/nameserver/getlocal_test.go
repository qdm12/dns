package nameserver

import (
	"errors"
	"net"
	"net/netip"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_GetPrivateDNSServers(t *testing.T) { //nolint:maintidx // Table of settings combinations.
	t.Parallel()

	errSystemNameservers := errors.New("system nameservers failure")
	errInterfaceAddrs := errors.New("interface addresses failure")

	testCases := map[string]struct {
		systemNameservers    []netip.Addr
		systemNameserversErr error
		// interfaceAddrsErr is set to a non-nil error to assert the interface
		// addresses are not listed, since listing them would fail the call.
		interfaceAddrsErr   error
		interfaceAddrs      []net.Addr
		settings            SettingsPrivateDNS
		expectedErr         error
		expectedNameservers []netip.Addr
	}{
		"public_nameservers_are_dropped": {
			systemNameservers: []netip.Addr{
				netip.MustParseAddr("8.8.8.8"),
				netip.MustParseAddr("2001:db8::1"),
			},
			expectedNameservers: []netip.Addr{},
		},
		"private_and_loopback_nameservers_are_selected": {
			systemNameservers: []netip.Addr{
				netip.MustParseAddr("8.8.8.8"),
				netip.MustParseAddr("192.168.1.1"),
				netip.MustParseAddr("127.0.0.1"),
				netip.MustParseAddr("fd00::1"),
				netip.MustParseAddr("2001:db8::1"),
			},
			expectedNameservers: []netip.Addr{
				netip.MustParseAddr("192.168.1.1"),
				netip.MustParseAddr("127.0.0.1"),
				netip.MustParseAddr("fd00::1"),
			},
		},
		"docker_embedded_dns_nameserver_is_selected": {
			systemNameservers: []netip.Addr{
				netip.MustParseAddr("127.0.0.1"),
				netip.MustParseAddr("127.0.0.11"),
			},
			interfaceAddrs: []net.Addr{
				&net.IPNet{
					IP:   net.IPv4(127, 0, 0, 1),
					Mask: net.CIDRMask(8, 32),
				},
			},
			settings: SettingsPrivateDNS{
				ExcludeOwnIPv4Addresses: true,
			},
			// The Docker embedded DNS server is not an interface address,
			// so it survives the own addresses exclusion.
			expectedNameservers: []netip.Addr{
				netip.MustParseAddr("127.0.0.11"),
			},
		},
		"public_cidrs_as_local": {
			systemNameservers: []netip.Addr{
				netip.MustParseAddr("8.8.8.8"),
				netip.MustParseAddr("8.8.4.4"),
				netip.MustParseAddr("2001:db8::1"),
			},
			settings: SettingsPrivateDNS{
				PublicCIDRsAsLocal: []netip.Prefix{
					netip.MustParsePrefix("8.8.8.0/24"),
					netip.MustParsePrefix("2001:db8::/32"),
				},
			},
			expectedNameservers: []netip.Addr{
				netip.MustParseAddr("8.8.8.8"),
				netip.MustParseAddr("2001:db8::1"),
			},
		},
		"own_addresses_kept_by_default": {
			systemNameservers: []netip.Addr{
				netip.MustParseAddr("127.0.0.1"),
				netip.MustParseAddr("10.0.0.2"),
			},
			// Not listed because no own address exclusion is enabled.
			interfaceAddrsErr: errInterfaceAddrs,
			expectedNameservers: []netip.Addr{
				netip.MustParseAddr("127.0.0.1"),
				netip.MustParseAddr("10.0.0.2"),
			},
		},
		"own_addresses_excluded": {
			systemNameservers: []netip.Addr{
				netip.MustParseAddr("127.0.0.1"),
				netip.MustParseAddr("127.0.0.11"),
				netip.MustParseAddr("10.0.0.2"),
				netip.MustParseAddr("::1"),
				netip.MustParseAddr("fd00::1"),
				netip.MustParseAddr("192.168.1.1"),
			},
			interfaceAddrs: []net.Addr{
				&net.IPNet{
					IP:   net.IPv4(127, 0, 0, 1),
					Mask: net.CIDRMask(8, 32),
				},
				&net.IPNet{
					IP:   net.IPv4(10, 0, 0, 2),
					Mask: net.CIDRMask(24, 32),
				},
				&net.IPNet{
					IP:   net.ParseIP("::1"),
					Mask: net.CIDRMask(128, 128),
				},
			},
			settings: SettingsPrivateDNS{
				ExcludeOwnIPv4Addresses: true,
				ExcludeOwnIPv6Addresses: true,
			},
			expectedNameservers: []netip.Addr{
				netip.MustParseAddr("127.0.0.11"),
				netip.MustParseAddr("fd00::1"),
				netip.MustParseAddr("192.168.1.1"),
			},
		},
		"own_ipv4_addresses_only_excluded": {
			systemNameservers: []netip.Addr{
				netip.MustParseAddr("127.0.0.1"),
				netip.MustParseAddr("::1"),
				netip.MustParseAddr("fd00::1"),
			},
			interfaceAddrs: []net.Addr{
				&net.IPNet{
					IP:   net.IPv4(127, 0, 0, 1),
					Mask: net.CIDRMask(8, 32),
				},
				&net.IPNet{
					IP:   net.ParseIP("::1"),
					Mask: net.CIDRMask(128, 128),
				},
			},
			settings: SettingsPrivateDNS{
				ExcludeOwnIPv4Addresses: true,
			},
			expectedNameservers: []netip.Addr{
				netip.MustParseAddr("::1"),
				netip.MustParseAddr("fd00::1"),
			},
		},
		"own_ipv6_addresses_only_excluded": {
			systemNameservers: []netip.Addr{
				netip.MustParseAddr("127.0.0.1"),
				netip.MustParseAddr("::1"),
				netip.MustParseAddr("fd00::1"),
			},
			interfaceAddrs: []net.Addr{
				&net.IPNet{
					IP:   net.IPv4(127, 0, 0, 1),
					Mask: net.CIDRMask(8, 32),
				},
				&net.IPNet{
					IP:   net.ParseIP("::1"),
					Mask: net.CIDRMask(128, 128),
				},
			},
			settings: SettingsPrivateDNS{
				ExcludeOwnIPv6Addresses: true,
			},
			expectedNameservers: []netip.Addr{
				netip.MustParseAddr("127.0.0.1"),
				netip.MustParseAddr("fd00::1"),
			},
		},
		"exclude_addresses": {
			systemNameservers: []netip.Addr{
				netip.MustParseAddr("127.0.0.1"),
				netip.MustParseAddr("127.0.0.11"),
				netip.MustParseAddr("fd00::1"),
			},
			// Not listed because no own address exclusion is enabled.
			interfaceAddrsErr: errInterfaceAddrs,
			settings: SettingsPrivateDNS{
				ExcludeAddresses: []netip.Addr{
					netip.MustParseAddr("127.0.0.1"),
					netip.MustParseAddr("2001:db8::1"),
				},
			},
			expectedNameservers: []netip.Addr{
				netip.MustParseAddr("127.0.0.11"),
				netip.MustParseAddr("fd00::1"),
			},
		},
		"exclude_addresses_mapped_in_ipv6_is_unmapped": {
			systemNameservers: []netip.Addr{
				netip.MustParseAddr("10.0.0.2"),
				netip.MustParseAddr("192.168.1.1"),
			},
			interfaceAddrsErr: errInterfaceAddrs,
			settings: SettingsPrivateDNS{
				ExcludeAddresses: []netip.Addr{
					netip.MustParseAddr("::ffff:10.0.0.2"),
				},
			},
			expectedNameservers: []netip.Addr{
				netip.MustParseAddr("192.168.1.1"),
			},
		},
		"unspecified_exclude_addresses_exclude_nothing": {
			systemNameservers: []netip.Addr{
				netip.MustParseAddr("127.0.0.1"),
				netip.MustParseAddr("::1"),
			},
			interfaceAddrsErr: errInterfaceAddrs,
			settings: SettingsPrivateDNS{
				ExcludeAddresses: []netip.Addr{
					netip.IPv4Unspecified(),
					netip.IPv6Unspecified(),
				},
			},
			expectedNameservers: []netip.Addr{
				netip.MustParseAddr("127.0.0.1"),
				netip.MustParseAddr("::1"),
			},
		},
		"own_ipv4_address_written_as_mapped_in_ipv6_excluded": {
			systemNameservers: []netip.Addr{
				netip.MustParseAddr("::ffff:10.0.0.2"),
				netip.MustParseAddr("192.168.1.1"),
			},
			interfaceAddrs: []net.Addr{
				&net.IPNet{
					IP: net.IP{
						0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, 10, 0, 0, 2,
					},
					Mask: net.CIDRMask(120, 128),
				},
			},
			settings: SettingsPrivateDNS{
				ExcludeOwnIPv4Addresses: true,
			},
			expectedNameservers: []netip.Addr{
				netip.MustParseAddr("192.168.1.1"),
			},
		},
		"own_address_of_public_cidr_considered_local_is_excluded": {
			systemNameservers: []netip.Addr{
				netip.MustParseAddr("8.8.8.8"),
				netip.MustParseAddr("8.8.4.4"),
			},
			interfaceAddrs: []net.Addr{
				&net.IPNet{
					IP:   net.IPv4(8, 8, 8, 8),
					Mask: net.CIDRMask(32, 32),
				},
			},
			settings: SettingsPrivateDNS{
				PublicCIDRsAsLocal: []netip.Prefix{
					netip.MustParsePrefix("8.8.0.0/16"),
				},
				ExcludeOwnIPv4Addresses: true,
			},
			expectedNameservers: []netip.Addr{
				netip.MustParseAddr("8.8.4.4"),
			},
		},
		"error_getting_system_nameservers": {
			systemNameserversErr: errSystemNameservers,
			// Not listed because the system nameservers are read first.
			interfaceAddrsErr: errInterfaceAddrs,
			settings: SettingsPrivateDNS{
				ExcludeOwnIPv4Addresses: true,
				ExcludeOwnIPv6Addresses: true,
			},
			expectedErr: errSystemNameservers,
		},
		"error_listing_interface_addresses_ipv4": {
			systemNameservers: []netip.Addr{
				netip.MustParseAddr("127.0.0.1"),
			},
			interfaceAddrsErr: errInterfaceAddrs,
			settings: SettingsPrivateDNS{
				ExcludeOwnIPv4Addresses: true,
			},
			expectedErr: errInterfaceAddrs,
		},
		"error_listing_interface_addresses_ipv6": {
			systemNameservers: []netip.Addr{
				netip.MustParseAddr("::1"),
			},
			interfaceAddrsErr: errInterfaceAddrs,
			settings: SettingsPrivateDNS{
				ExcludeOwnIPv6Addresses: true,
			},
			expectedErr: errInterfaceAddrs,
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			nameservers, err := getPrivateDNSServers(
				func() ([]netip.Addr, error) {
					return testCase.systemNameservers, testCase.systemNameserversErr
				},
				func() ([]net.Addr, error) {
					return testCase.interfaceAddrs, testCase.interfaceAddrsErr
				},
				testCase.settings,
			)

			switch {
			case testCase.expectedErr != nil:
				require.ErrorIs(t, err, testCase.expectedErr)
				assert.Nil(t, nameservers)
			default:
				require.NoError(t, err)
				assert.Equal(t, testCase.expectedNameservers, nameservers)
			}
		})
	}
}

func Test_interfaceAddrsToAddresses(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		interfaceAddrs []net.Addr
		ipv4           bool
		ipv6           bool
		expected       []netip.Addr
	}{
		"nil_interface_addresses": {
			ipv4:     true,
			ipv6:     true,
			expected: []netip.Addr{},
		},
		"no_family_selected": {
			interfaceAddrs: []net.Addr{
				&net.IPNet{
					IP:   net.IPv4(10, 0, 0, 2),
					Mask: net.CIDRMask(24, 32),
				},
			},
			expected: []netip.Addr{},
		},
		"ipv4": {
			interfaceAddrs: []net.Addr{
				&net.IPNet{
					IP:   net.IPv4(10, 0, 0, 2),
					Mask: net.CIDRMask(24, 32),
				},
			},
			ipv4: true,
			ipv6: true,
			expected: []netip.Addr{
				netip.MustParseAddr("10.0.0.2"),
			},
		},
		"ipv4_mapped_in_ipv6_is_unmapped": {
			interfaceAddrs: []net.Addr{
				&net.IPNet{
					IP: net.IP{
						0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0xff, 10, 0, 0, 2,
					},
					Mask: net.CIDRMask(120, 128),
				},
			},
			ipv4: true,
			expected: []netip.Addr{
				netip.MustParseAddr("10.0.0.2"),
			},
		},
		"ipv6": {
			interfaceAddrs: []net.Addr{
				&net.IPNet{
					IP:   net.ParseIP("2001:db8::1"),
					Mask: net.CIDRMask(64, 128),
				},
			},
			ipv6: true,
			expected: []netip.Addr{
				netip.MustParseAddr("2001:db8::1"),
			},
		},
		"both_families": {
			interfaceAddrs: []net.Addr{
				&net.IPNet{
					IP:   net.IPv4(10, 0, 0, 2),
					Mask: net.CIDRMask(24, 32),
				},
				&net.IPNet{
					IP:   net.ParseIP("2001:db8::1"),
					Mask: net.CIDRMask(64, 128),
				},
			},
			ipv4: true,
			ipv6: true,
			expected: []netip.Addr{
				netip.MustParseAddr("10.0.0.2"),
				netip.MustParseAddr("2001:db8::1"),
			},
		},
		"non_ip_network_entry_is_ignored": {
			interfaceAddrs: []net.Addr{
				&net.IPAddr{IP: net.IPv4(10, 0, 0, 9)},
			},
			ipv4:     true,
			ipv6:     true,
			expected: []netip.Addr{},
		},
		"invalid_ip_length_is_ignored": {
			interfaceAddrs: []net.Addr{
				&net.IPNet{
					IP:   net.IP{1, 2, 3},
					Mask: net.CIDRMask(24, 32),
				},
			},
			ipv4:     true,
			ipv6:     true,
			expected: []netip.Addr{},
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			addresses := interfaceAddrsToAddresses(testCase.interfaceAddrs,
				testCase.ipv4, testCase.ipv6)

			assert.Equal(t, testCase.expected, addresses)
		})
	}
}

func Test_addrContainedByAnyPrefix(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		address  netip.Addr
		prefixes []netip.Prefix
		matched  bool
	}{
		"no_prefixes": {
			address: netip.MustParseAddr("8.8.8.8"),
			matched: false,
		},
		"address_not_in_prefixes": {
			address: netip.MustParseAddr("8.8.4.4"),
			prefixes: []netip.Prefix{
				netip.MustParsePrefix("1.1.1.0/24"),
			},
			matched: false,
		},
		"address_in_prefixes": {
			address: netip.MustParseAddr("8.8.8.8"),
			prefixes: []netip.Prefix{
				netip.MustParsePrefix("1.1.1.0/24"),
				netip.MustParsePrefix("8.8.8.0/24"),
			},
			matched: true,
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			matched := addrContainedByAnyPrefix(testCase.address, testCase.prefixes)

			assert.Equal(t, testCase.matched, matched)
		})
	}
}
