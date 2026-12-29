// Package dnsmsg contains helpers around the github.com/miekg/dns
// message type.
package dnsmsg

import (
	"github.com/miekg/dns"
)

// maxAdvertisedUDPPayloadSize is the UDP payload size advertised in the
// OPT record of the responses, it is the largest UDP payload which
// avoids IP fragmentation over standard IPv4 and IPv6 links.
const maxAdvertisedUDPPayloadSize = 1232

// SetReply sets the response header fields derived from the request
// (id, response bit, opcode, RD and CD bits, and question), and
// preserves the response code of the response.
//
// This is required because dns.Msg.SetReply unconditionally sets the
// rcode to NOERROR (RcodeSuccess). Calling it on a response received
// from an upstream resolver rewrites error rcodes such as NXDOMAIN,
// SERVFAIL and REFUSED into NOERROR with 0 answers (NODATA).
// This breaks musl libc resolvers (Alpine images): when a name is
// suffixed with a search domain, glibc moves on to the next search
// domain after a NODATA answer, whereas musl considers NODATA to be
// final and fails the lookup. See
// https://github.com/passteque/gluetun/issues/3552
//
// It also sets the fields this server must always set on the responses
// it writes to its clients, see finalize.
//
// To build a response with an explicit rcode, use SetRcode instead,
// which sets the reply fields and the rcode at once.
func SetReply(response, request *dns.Msg) *dns.Msg {
	rcode := response.Rcode
	response.SetReply(request)
	response.Rcode = rcode
	finalize(response, request)
	return response
}

// SetRcode sets the reply fields of the response for the given request
// as well as the given rcode, like [dns.Msg.SetRcode] does, and adds
// the fields this server must always set on the responses it writes to
// its clients, see finalize.
func SetRcode(response, request *dns.Msg, rcode int) *dns.Msg {
	response.SetRcode(request, rcode)
	finalize(response, request)
	return response
}

// finalize sets the fields every response written to a client must
// carry, whatever the upstream response held:
//   - name compression, because [dns.Msg.Pack] only compresses when
//     the message asks for it and messages decoded from the wire do
//     not ask for it, which makes answers up to twice as large as
//     they need to be;
//   - the RecursionAvailable flag, because this server recurses on
//     behalf of its clients;
//   - an OPT record if and only if the request held one (EDNS0 is
//     negotiated by the client), replacing any OPT carried over from
//     the upstream exchange: the upstream OPT describes the upstream
//     connection (its payload size, its padding), not the client one.
//     The advertised UDP payload size is this server's receive
//     capacity; honoring the client's advertised size when writing
//     the response is the transport's job, see pkg server;
//   - empty question, answer, authority and additional sections to
//     nil, so the response shape is deterministic: [dns.Msg.Copy]
//     turns nil sections into empty ones and responses are copied
//     after being received, see the localdns middleware.
func finalize(response, request *dns.Msg) {
	response.Compress = true
	response.RecursionAvailable = true

	if len(response.Question) == 0 {
		response.Question = nil
	}
	if len(response.Answer) == 0 {
		response.Answer = nil
	}
	if len(response.Ns) == 0 {
		response.Ns = nil
	}

	// Drop any OPT carried over from the upstream exchange.
	extra := response.Extra[:0]
	for _, rr := range response.Extra {
		if rr.Header().Rrtype == dns.TypeOPT {
			continue
		}
		extra = append(extra, rr)
	}
	if len(extra) == 0 {
		response.Extra = nil
	} else {
		response.Extra = extra
	}

	requestOpt := request.IsEdns0()
	if requestOpt == nil {
		return
	}

	opt := new(dns.OPT)
	opt.Hdr.Name = "."
	opt.Hdr.Rrtype = dns.TypeOPT
	opt.SetUDPSize(maxAdvertisedUDPPayloadSize)
	response.Extra = append(response.Extra, opt)
}
