package config

import (
	"net/netip"
	"testing"

	"github.com/qdm12/dns/v2/pkg/nameserver"
	"github.com/stretchr/testify/assert"
)

func Test_LocalDNSServerExclusions(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		listeningAddress string
		expected         nameserver.SettingsPrivateDNS
	}{
		"empty_listening_address": {
			// All interfaces on any available port.
			listeningAddress: "",
		},
		"no_port": {
			listeningAddress: "127.0.0.1",
		},
		"wildcard_port_53": {
			listeningAddress: ":53",
			expected: nameserver.SettingsPrivateDNS{
				ExcludeOwnIPv4Addresses: true,
				ExcludeOwnIPv6Addresses: true,
			},
		},
		"wildcard_port_5353": {
			// Not the port local requests are forwarded to.
			listeningAddress: ":5353",
		},
		"wildcard_port_zero": {
			// Any available port.
			listeningAddress: ":0",
		},
		"wildcard_ipv4_port_53": {
			listeningAddress: "0.0.0.0:53",
			expected: nameserver.SettingsPrivateDNS{
				ExcludeOwnIPv4Addresses: true,
			},
		},
		"wildcard_ipv6_port_53": {
			// Answers IPv4 requests too.
			listeningAddress: "[::]:53",
			expected: nameserver.SettingsPrivateDNS{
				ExcludeOwnIPv4Addresses: true,
				ExcludeOwnIPv6Addresses: true,
			},
		},
		"loopback_ipv4_port_53": {
			listeningAddress: "127.0.0.1:53",
			expected: nameserver.SettingsPrivateDNS{
				ExcludeAddresses: []netip.Addr{netip.MustParseAddr("127.0.0.1")},
			},
		},
		"loopback_ipv6_port_53": {
			listeningAddress: "[::1]:53",
			expected: nameserver.SettingsPrivateDNS{
				ExcludeAddresses: []netip.Addr{netip.MustParseAddr("::1")},
			},
		},
		"private_ipv4_port_53": {
			listeningAddress: "192.168.1.10:53",
			expected: nameserver.SettingsPrivateDNS{
				ExcludeAddresses: []netip.Addr{netip.MustParseAddr("192.168.1.10")},
			},
		},
		"private_ipv4_port_5353": {
			listeningAddress: "192.168.1.10:5353",
		},
		"hostname_port_53": {
			listeningAddress: "server.example:53",
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			exclusions := LocalDNSServerExclusions(testCase.listeningAddress)

			assert.Equal(t, testCase.expected, exclusions)
		})
	}
}
