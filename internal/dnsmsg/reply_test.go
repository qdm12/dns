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
		rcode int
	}{
		"success":         {rcode: dns.RcodeSuccess},
		"name_error":      {rcode: dns.RcodeNameError},
		"server_failure":  {rcode: dns.RcodeServerFailure},
		"refused":         {rcode: dns.RcodeRefused},
		"not_implemented": {rcode: dns.RcodeNotImplemented},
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
			response := &dns.Msg{
				MsgHdr: dns.MsgHdr{Rcode: testCase.rcode},
				Ns:     []dns.RR{soa},
			}

			SetReply(response, request)

			expectedResponse := &dns.Msg{
				MsgHdr: dns.MsgHdr{
					Id:               requestID,
					Response:         true,
					Opcode:           dns.OpcodeQuery,
					RecursionDesired: true,
					// Kept from the response given, whatever it is.
					Rcode: testCase.rcode,
				},
				Question: []dns.Question{{
					Name:   "test.",
					Qtype:  dns.TypeA,
					Qclass: dns.ClassINET,
				}},
				Ns: []dns.RR{soa},
			}
			assert.Equal(t, expectedResponse, response)
		})
	}
}
