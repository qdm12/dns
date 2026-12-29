package dnsmsg

import (
	"testing"

	"github.com/miekg/dns"
	"github.com/stretchr/testify/assert"
)

func Test_SetReply(t *testing.T) {
	t.Parallel()

	const requestID uint16 = 1234

	testCases := map[string]struct {
		rcode         int
		requestEDNS   uint16 // 0 for no OPT record in the request
		responseEDNS  uint16 // 0 for no OPT record carried by the response
		responsePad   bool
		expectedOpt   uint16 // 0 for no OPT record expected in the response
		expectedPadIn bool
		emptySections bool
	}{
		"success":             {rcode: dns.RcodeSuccess},
		"name_error":          {rcode: dns.RcodeNameError},
		"server_failure":      {rcode: dns.RcodeServerFailure},
		"refused":             {rcode: dns.RcodeRefused},
		"not_implemented":     {rcode: dns.RcodeNotImplemented},
		"edns0_echoed":        {requestEDNS: 1232, expectedOpt: 1232},
		"edns0_capped":        {requestEDNS: 4096, expectedOpt: 1232},
		"edns0_below_minimum": {requestEDNS: 256, expectedOpt: 1232},
		"edns0_absent_in_request": {
			// An OPT record from upstream must not leak to a
			// client which did not ask for EDNS0.
			responseEDNS: 1232,
			expectedOpt:  0,
		},
		"edns0_upstream_replaced": {
			requestEDNS:  1232,
			responseEDNS: 4096,
			responsePad:  true,
			expectedOpt:  1232,
		},
		"empty_sections_normalized_to_nil": {
			// dns.Msg.Copy turns nil sections into empty ones and
			// responses are copied after being received, so empty
			// sections must come back as nil.
			emptySections: true,
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			request := &dns.Msg{
				MsgHdr: dns.MsgHdr{
					Id:               requestID,
					RecursionDesired: true,
				},
				Question: []dns.Question{{
					Name:   "test.",
					Qtype:  dns.TypeA,
					Qclass: dns.ClassINET,
				}},
			}
			if testCase.requestEDNS > 0 {
				request.SetEdns0(testCase.requestEDNS, false)
			}

			// The authority section, holding the SOA of a negative
			// answer, must survive the reply fields being set.
			soa := &dns.SOA{
				Hdr: dns.RR_Header{
					Name:   "test.",
					Rrtype: dns.TypeSOA,
					Class:  dns.ClassINET,
					Ttl:    300,
				},
				Ns:      "ns1.test.",
				Mbox:    "admin.test.",
				Serial:  1,
				Refresh: 2,
				Retry:   3,
				Expire:  4,
				Minttl:  300,
			}
			response := &dns.Msg{MsgHdr: dns.MsgHdr{Rcode: testCase.rcode}}
			if testCase.emptySections {
				response.Answer = []dns.RR{}
				response.Ns = []dns.RR{}
				response.Extra = []dns.RR{}
			} else {
				response.Ns = []dns.RR{soa}
			}
			if testCase.responseEDNS > 0 {
				response.SetEdns0(testCase.responseEDNS, false)
				if testCase.responsePad {
					opt := response.IsEdns0()
					opt.Option = []dns.EDNS0{&dns.EDNS0_PADDING{
						Padding: []byte{0},
					}}
				}
			}

			SetReply(response, request)

			expectedResponse := &dns.Msg{
				MsgHdr: dns.MsgHdr{
					Id:                 requestID,
					Response:           true,
					Opcode:             dns.OpcodeQuery,
					RecursionDesired:   true,
					RecursionAvailable: true,
					// Kept from the response given, whatever it is.
					Rcode: testCase.rcode,
				},
				Compress: true,
				Question: []dns.Question{{
					Name:   "test.",
					Qtype:  dns.TypeA,
					Qclass: dns.ClassINET,
				}},
			}
			if !testCase.emptySections {
				expectedResponse.Ns = []dns.RR{soa}
			}
			if testCase.expectedOpt > 0 {
				expectedOpt := new(dns.OPT)
				expectedOpt.Hdr.Name = "."
				expectedOpt.Hdr.Rrtype = dns.TypeOPT
				expectedOpt.SetUDPSize(testCase.expectedOpt)
				expectedResponse.Extra = []dns.RR{expectedOpt}
			}
			assert.Equal(t, expectedResponse, response)
		})
	}
}

func Test_SetRcode(t *testing.T) {
	t.Parallel()

	const requestID uint16 = 1234

	testCases := map[string]struct {
		rcode       int
		requestEDNS uint16
	}{
		"server_failure_without_edns0": {
			rcode: dns.RcodeServerFailure,
		},
		"name_error_with_edns0": {
			rcode:       dns.RcodeNameError,
			requestEDNS: 1232,
		},
		"refused_with_edns0": {
			rcode:       dns.RcodeRefused,
			requestEDNS: 4096,
		},
	}

	for name, testCase := range testCases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			request := &dns.Msg{
				MsgHdr: dns.MsgHdr{
					Id:               requestID,
					RecursionDesired: true,
				},
				Question: []dns.Question{{
					Name:   "test.",
					Qtype:  dns.TypeA,
					Qclass: dns.ClassINET,
				}},
			}
			if testCase.requestEDNS > 0 {
				request.SetEdns0(testCase.requestEDNS, false)
			}

			response := SetRcode(new(dns.Msg), request, testCase.rcode)

			expectedResponse := &dns.Msg{
				MsgHdr: dns.MsgHdr{
					Id:                 requestID,
					Response:           true,
					Opcode:             dns.OpcodeQuery,
					RecursionDesired:   true,
					RecursionAvailable: true,
					Rcode:              testCase.rcode,
				},
				Compress: true,
				Question: []dns.Question{{
					Name:   "test.",
					Qtype:  dns.TypeA,
					Qclass: dns.ClassINET,
				}},
			}
			if testCase.requestEDNS > 0 {
				expectedOpt := new(dns.OPT)
				expectedOpt.Hdr.Name = "."
				expectedOpt.Hdr.Rrtype = dns.TypeOPT
				expectedOpt.SetUDPSize(1232)
				expectedResponse.Extra = []dns.RR{expectedOpt}
			}
			assert.Equal(t, expectedResponse, response)
		})
	}
}
