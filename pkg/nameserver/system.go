package nameserver

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"github.com/qdm12/gosettings"
)

type SettingsSystemDNS struct {
	// IPs is the IP addresses to use for the DNS.
	// It defaults to [127.0.0.1] if nil.
	IPs []netip.Addr
	// ResolvPath is the path to the resolv configuration file.
	// It defaults to /etc/resolv.conf.
	ResolvPath string
}

func (s *SettingsSystemDNS) SetDefaults() {
	s.IPs = gosettings.DefaultSlice(s.IPs, []netip.Addr{netip.AddrFrom4([4]byte{127, 0, 0, 1})})
	s.ResolvPath = gosettings.DefaultComparable(s.ResolvPath, "/etc/resolv.conf")
}

var ErrResolvPathIsDirectory = errors.New("resolv path is a directory")

func (s *SettingsSystemDNS) Validate() (err error) {
	stat, err := os.Stat(s.ResolvPath)
	switch {
	case errors.Is(err, os.ErrNotExist): // it will be created
	case err != nil:
		return fmt.Errorf("stating resolv path: %w", err)
	case stat.IsDir():
		return fmt.Errorf("%w: %s", ErrResolvPathIsDirectory, s.ResolvPath)
	}
	return nil
}

// GetSystemDNSServers returns the nameserver addresses declared in the resolv
// configuration file at resolvPath, in file order. Malformed nameserver lines
// are ignored.
func GetSystemDNSServers(resolvPath string) (ips []netip.Addr, err error) {
	data, err := os.ReadFile(resolvPath)
	if err != nil {
		return nil, fmt.Errorf("reading resolv file: %w", err)
	}
	return parseResolvNameservers(string(data)), nil
}

// UseDNSSystemWide changes the nameserver to use for DNS system wide.
// If [SettingsSystemDNS.ResolvPath] is empty, it defaults to /etc/resolv.conf.
// If the file already declares exactly the [settings.IPs] nameservers, compared
// as sets and order-insensitively, the file is left untouched, which keeps it
// usable on read-only mounts and preserves its other lines as-is.
// Otherwise the file is patched, and a write failure wrapping
// [os.ErrPermission] is expected when [SettingsSystemDNS.ResolvPath] is a
// read-only mount, as on Kubernetes or rootless Podman; it is meant to be
// handled (for example warned about) by the caller, not treated as fatal.
func UseDNSSystemWide(settings SettingsSystemDNS) (err error) {
	settings.SetDefaults()

	stat, err := os.Stat(settings.ResolvPath)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return createResolvFile(settings.ResolvPath, settings.IPs)
	case err != nil:
		return fmt.Errorf("stating resolv path: %w", err)
	case stat.IsDir():
		return fmt.Errorf("%w: %s", ErrResolvPathIsDirectory, settings.ResolvPath)
	}

	data, err := os.ReadFile(settings.ResolvPath)
	if err != nil {
		return fmt.Errorf("reading resolv file: %w", err)
	}
	existingIPs := parseResolvNameservers(string(data))
	// The file could change between this read and the write below, a TOCTOU
	// race accepted here since only one process is expected to manage it.
	if nameserversMatchAsSets(existingIPs, settings.IPs) {
		return nil
	}

	return patchResolvFile(settings.ResolvPath, data, settings.IPs)
}

func parseResolvNameservers(content string) (ips []netip.Addr) {
	for line := range strings.SplitSeq(content, "\n") {
		addr, declared := parseNameserverLine(line)
		if declared && addr.IsValid() {
			ips = append(ips, addr)
		}
	}
	return ips
}

// parseNameserverLine reports whether line declares a nameserver, following
// glibc: the first whitespace-delimited token, compared case-insensitively,
// equals "nameserver". It also returns the declared address, parsed with
// [netip.ParseAddr]; the zero [netip.Addr] is returned for a declared but
// malformed line, which callers still recognize as a nameserver line.
func parseNameserverLine(line string) (address netip.Addr, declared bool) {
	fields := strings.Fields(line)
	if len(fields) == 0 || !strings.EqualFold(fields[0], "nameserver") {
		return netip.Addr{}, false
	} else if len(fields) == 1 {
		return netip.Addr{}, true
	}
	address, err := netip.ParseAddr(fields[1])
	if err != nil {
		return netip.Addr{}, true
	}
	return address, true
}

// nameserversMatchAsSets reports whether both lists contain the same unique
// addresses, regardless of order and of duplicates within each list.
func nameserversMatchAsSets(ipsA, ipsB []netip.Addr) bool {
	setA := make(map[netip.Addr]struct{}, len(ipsA))
	for _, ip := range ipsA {
		setA[ip] = struct{}{}
	}
	setB := make(map[netip.Addr]struct{}, len(ipsB))
	for _, ip := range ipsB {
		setB[ip] = struct{}{}
	}
	return maps.Equal(setA, setB)
}

func createResolvFile(resolvPath string, ips []netip.Addr) (err error) {
	parentDirectory := filepath.Dir(resolvPath)
	const defaultPerms os.FileMode = 0o755
	err = os.MkdirAll(parentDirectory, defaultPerms)
	if err != nil {
		return fmt.Errorf("creating resolv path parent directory: %w", err)
	}

	const filePermissions os.FileMode = 0o600
	var data []byte
	for _, ip := range ips {
		data = append(data, []byte("nameserver "+ip.String()+"\n")...)
	}
	err = os.WriteFile(resolvPath, data, filePermissions)
	if err != nil {
		return fmt.Errorf("creating resolv file: %w", err)
	}
	return nil
}

func patchResolvFile(resolvPath string, data []byte, ips []netip.Addr) (err error) {
	lines := strings.Split(string(data), "\n")
	patchedLines := make([]string, 0, len(lines)+len(ips))
	for _, ip := range ips {
		patchedLines = append(patchedLines, "nameserver "+ip.String())
	}
	for _, line := range lines {
		_, declared := parseNameserverLine(line)
		if !declared {
			patchedLines = append(patchedLines, line)
		}
	}

	patchedString := strings.Join(patchedLines, "\n")
	patchedString = strings.TrimRight(patchedString, "\n")
	hadTrailNewLine := patchedLines[len(patchedLines)-1] == ""
	if hadTrailNewLine {
		patchedString += "\n"
	}

	patchedData := []byte(patchedString)
	const permissions os.FileMode = 0o600
	err = os.WriteFile(resolvPath, patchedData, permissions) //nolint:gosec
	if err != nil {
		return fmt.Errorf("writing resolv file: %w", err)
	}
	return nil
}
