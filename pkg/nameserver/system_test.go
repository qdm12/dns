package nameserver

import (
	"net/netip"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func Test_UseDNSSystemWide(t *testing.T) {
	t.Parallel()

	makeResolvFile := func(t *testing.T, content string) (resolvConfPath string) {
		t.Helper()
		resolvConfPath = filepath.Join(t.TempDir(), "resolv.conf")
		err := os.WriteFile(resolvConfPath, []byte(content), 0o600)
		require.NoError(t, err)
		return resolvConfPath
	}

	testCases := map[string]struct {
		makeResolvPath  func(t *testing.T) (resolvConfPath string)
		ips             []netip.Addr
		expectUntouched bool
		skipIfRoot      bool
		expectedContent string
	}{
		"file_absent_creates_it": {
			makeResolvPath: func(t *testing.T) (resolvConfPath string) {
				t.Helper()
				return filepath.Join(t.TempDir(), "resolv.conf")
			},
			ips:             []netip.Addr{netip.AddrFrom4([4]byte{1, 1, 1, 1})},
			expectedContent: "nameserver 1.1.1.1\n",
		},
		"empty_file_is_patched": {
			makeResolvPath: func(t *testing.T) (resolvConfPath string) {
				t.Helper()
				return makeResolvFile(t, "")
			},
			ips:             []netip.Addr{netip.AddrFrom4([4]byte{1, 1, 1, 1})},
			expectedContent: "nameserver 1.1.1.1\n",
		},
		"matching_nameservers_read_only_file_is_untouched": {
			// A read-only mount: any write attempt would fail with a
			// permission error, so success proves no write happened.
			makeResolvPath: func(t *testing.T) (resolvConfPath string) {
				t.Helper()
				resolvConfPath = makeResolvFile(t,
					"search example.com\nnameserver 1.1.1.1\noptions ndots:1\n")
				err := os.Chmod(resolvConfPath, 0o444)
				require.NoError(t, err)
				return resolvConfPath
			},
			ips:             []netip.Addr{netip.AddrFrom4([4]byte{1, 1, 1, 1})},
			expectUntouched: true,
			skipIfRoot:      true,
			expectedContent: "search example.com\nnameserver 1.1.1.1\noptions ndots:1\n",
		},
		"matching_nameservers_different_order_and_duplicates_is_untouched": {
			makeResolvPath: func(t *testing.T) (resolvConfPath string) {
				t.Helper()
				return makeResolvFile(t,
					"nameserver 8.8.8.8\nnameserver 1.1.1.1\nnameserver 8.8.8.8\n")
			},
			ips: []netip.Addr{
				netip.AddrFrom4([4]byte{1, 1, 1, 1}),
				netip.AddrFrom4([4]byte{8, 8, 8, 8}),
			},
			expectUntouched: true,
			expectedContent: "nameserver 8.8.8.8\nnameserver 1.1.1.1\nnameserver 8.8.8.8\n",
		},
		"mismatch_patches_every_nameserver_shaped_line": {
			makeResolvPath: func(t *testing.T) (resolvConfPath string) {
				t.Helper()
				return makeResolvFile(t, "search example.com\n"+
					"nameserver 9.9.9.9\n"+
					"Nameserver\t8.8.8.8\n"+
					"nameserver not-an-ip\n"+
					"nameserver 1.1.1.1\n"+
					"options ndots:1\n")
			},
			ips: []netip.Addr{
				netip.AddrFrom4([4]byte{2, 2, 2, 2}),
				netip.AddrFrom4([4]byte{3, 3, 3, 3}),
			},
			expectedContent: "nameserver 2.2.2.2\nnameserver 3.3.3.3\n" +
				"search example.com\noptions ndots:1\n",
		},
	}
	for testName, testCase := range testCases {
		t.Run(testName, func(t *testing.T) {
			t.Parallel()

			if testCase.skipIfRoot && os.Geteuid() == 0 {
				t.Skip("running as root: file permissions are not enforced")
			}

			resolvConfPath := testCase.makeResolvPath(t)

			var beforeModTime time.Time
			if testCase.expectUntouched {
				stat, err := os.Stat(resolvConfPath)
				require.NoError(t, err)
				beforeModTime = stat.ModTime()
			}

			settings := SettingsSystemDNS{
				ResolvPath: resolvConfPath,
				IPs:        testCase.ips,
			}
			err := UseDNSSystemWide(settings)

			require.NoError(t, err)
			data, err := os.ReadFile(resolvConfPath)
			require.NoError(t, err)
			assert.Equal(t, testCase.expectedContent, string(data))
			if testCase.expectUntouched {
				afterStat, err := os.Stat(resolvConfPath)
				require.NoError(t, err)
				assert.True(t, beforeModTime.Equal(afterStat.ModTime()),
					"file modification time changed, expected no write")
			}
		})
	}
}

func Test_GetSystemDNSServers(t *testing.T) {
	t.Parallel()

	testCases := map[string]struct {
		makeResolvPath func(t *testing.T) (resolvConfPath string)
		expectedIps    []netip.Addr
		expectedErr    error
	}{
		"file_order_tab_separated_case_insensitive_malformed_ignored": {
			makeResolvPath: func(t *testing.T) (resolvConfPath string) {
				t.Helper()
				resolvConfPath = filepath.Join(t.TempDir(), "resolv.conf")
				content := "search example.com\n" +
					"nameserver 1.1.1.1\n" +
					"nameserver\t10.96.0.10\n" +
					"NameServer 8.8.8.8\n" +
					"nameserver not-an-ip\n" +
					"nameserver\n" +
					"options ndots:1\n"
				err := os.WriteFile(resolvConfPath, []byte(content), 0o600)
				require.NoError(t, err)
				return resolvConfPath
			},
			expectedIps: []netip.Addr{
				netip.AddrFrom4([4]byte{1, 1, 1, 1}),
				netip.AddrFrom4([4]byte{10, 96, 0, 10}),
				netip.AddrFrom4([4]byte{8, 8, 8, 8}),
			},
		},
		"no_nameserver_lines_returns_no_addresses": {
			makeResolvPath: func(t *testing.T) (resolvConfPath string) {
				t.Helper()
				resolvConfPath = filepath.Join(t.TempDir(), "resolv.conf")
				content := "# comment\nsearch example.com\noptions ndots:1\n"
				err := os.WriteFile(resolvConfPath, []byte(content), 0o600)
				require.NoError(t, err)
				return resolvConfPath
			},
		},
		"missing_path_errors": {
			makeResolvPath: func(t *testing.T) (resolvConfPath string) {
				t.Helper()
				return filepath.Join(t.TempDir(), "resolv.conf")
			},
			expectedErr: os.ErrNotExist,
		},
	}
	for testName, testCase := range testCases {
		t.Run(testName, func(t *testing.T) {
			t.Parallel()

			resolvConfPath := testCase.makeResolvPath(t)

			ips, err := GetSystemDNSServers(resolvConfPath)

			assert.ErrorIs(t, err, testCase.expectedErr)
			assert.Equal(t, testCase.expectedIps, ips)
		})
	}
}
