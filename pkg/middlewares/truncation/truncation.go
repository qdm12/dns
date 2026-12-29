// Package truncation provides a middleware which enforces the UDP
// payload size advertised by a client in its OPT record.
package truncation

import (
	"github.com/miekg/dns"
)

type Middleware struct{}

func New() (middleware *Middleware) {
	return new(Middleware)
}

func (m *Middleware) String() string { return "truncation" }

// Wrap wraps the DNS handler with the middleware.
func (m *Middleware) Wrap(next dns.Handler) dns.Handler { //nolint:ireturn
	return &truncatingHandler{next: next}
}

// truncatingHandler enforces the UDP payload size advertised by the
// client in its OPT record, per RFC 6891 sections 6.2.1 and 6.2.3:
// a response which does not fit is truncated (TC flag set) after
// dropping as many answer records as needed to fit. Sending more than
// the advertised size makes the answer unusable: the client discards
// it and the lookup fails, instead of retrying over TCP where the
// full answer is served.
//
// It must wrap the outermost handler so every response written by the
// middleware chain goes through it. It only applies to UDP, TCP
// responses are not size limited by the client's OPT record.
// See https://datatracker.ietf.org/doc/html/rfc6891#section-6.2.1 and
// https://datatracker.ietf.org/doc/html/rfc6891#section-6.2.3.
type truncatingHandler struct {
	next dns.Handler
}

func (h *truncatingHandler) ServeDNS(w dns.ResponseWriter, r *dns.Msg) {
	if w.RemoteAddr().Network() != "udp" {
		h.next.ServeDNS(w, r)
		return
	}

	// A client without an OPT record is limited to 512 bytes,
	// and so is a client advertising anything smaller per RFC 6891
	// section 6.2.3, the server must treat it as 512.
	maxSize := uint16(dns.MinMsgSize)
	opt := r.IsEdns0()
	if opt != nil && opt.UDPSize() > dns.MinMsgSize {
		maxSize = opt.UDPSize()
	}

	h.next.ServeDNS(&truncatingWriter{
		ResponseWriter: w,
		maxSize:        maxSize,
	}, r)
}

type truncatingWriter struct {
	dns.ResponseWriter

	maxSize uint16
}

func (w *truncatingWriter) WriteMsg(response *dns.Msg) error {
	truncateToFit(response, w.maxSize)
	return w.ResponseWriter.WriteMsg(response)
}

// truncateToFit drops answer records from the end of the response
// until it packs into at most maxSize bytes, and sets the TC flag when
// it dropped at least one record. A response which does not fit even
// without any answer keeps its header, question and OPT record, with
// the TC flag set.
func truncateToFit(response *dns.Msg, maxSize uint16) (truncated bool) {
	packed, err := response.Pack()
	if err != nil {
		// Unpackable response, let [dns.WriteMsg] report the error.
		return false
	}
	for len(packed) > int(maxSize) && len(response.Answer) > 0 {
		response.Answer = response.Answer[:len(response.Answer)-1]
		truncated = true
		packed, err = response.Pack()
		if err != nil {
			return false
		}
	}
	if truncated || len(packed) > int(maxSize) {
		// The response does not fit, even without any answer record:
		// the client must retry over TCP to get the full response.
		response.Truncated = true
	}
	return truncated
}
