package recorddrop

import (
	"fmt"

	"github.com/miekg/dns"
	"github.com/qdm12/dns/v2/internal/stateful"
)

type Middleware struct {
	dropRecordTypes map[uint16]struct{}
	logger          Logger
	metrics         Metrics
}

func New(settings Settings) (middleware *Middleware, err error) {
	err = settings.Validate()
	if err != nil {
		return nil, fmt.Errorf("settings validation: %w", err)
	}

	dropRecordTypes := make(map[uint16]struct{}, len(settings.DropRecordTypes))
	for _, recordType := range settings.DropRecordTypes {
		dropRecordTypes[recordType] = struct{}{}
	}

	return &Middleware{
		dropRecordTypes: dropRecordTypes,
		logger:          settings.Logger,
		metrics:         settings.Metrics,
	}, nil
}

func (m *Middleware) String() string {
	return "record drop"
}

func (m *Middleware) Wrap(next dns.Handler) dns.Handler { //nolint:ireturn
	if len(m.dropRecordTypes) == 0 {
		return next
	}

	return &handler{
		next:            next,
		dropRecordTypes: m.dropRecordTypes,
		logger:          m.logger,
		metrics:         m.metrics,
	}
}

func (m *Middleware) Stop() (err error) {
	return nil
}

type handler struct {
	next            dns.Handler
	dropRecordTypes map[uint16]struct{}
	logger          Logger
	metrics         Metrics
}

func (h *handler) ServeDNS(w dns.ResponseWriter, request *dns.Msg) {
	if droppedQuestion, dropped := h.questionDropped(request); dropped {
		recordType := dns.TypeToString[droppedQuestion.Qtype]
		h.metrics.RecordsDroppedInc(recordType)
		h.logger.Log("dropped " + recordType + " query of " +
			droppedQuestion.Name + " and answered with NODATA")
		response := new(dns.Msg).SetRcode(request, dns.RcodeSuccess)
		_ = w.WriteMsg(response)
		return
	}

	statefulWriter := stateful.NewWriter()
	h.next.ServeDNS(statefulWriter, request)
	response := statefulWriter.Response
	h.dropResponseRecords(response)
	_ = w.WriteMsg(response)
}

func (h *handler) questionDropped(request *dns.Msg) (droppedQuestion dns.Question, dropped bool) {
	for _, question := range request.Question {
		if _, ok := h.dropRecordTypes[question.Qtype]; ok {
			return question, true
		}
	}
	return dns.Question{}, false
}

// dropResponseRecords removes the dropped record types from the response
// answer section, in place. Responses shared between goroutines must be
// copies, which the cache middleware guarantees on cache hits.
func (h *handler) dropResponseRecords(response *dns.Msg) {
	// Kept answers stays nil until a dropped record is found, so a response
	// with nothing dropped is left untouched.
	var keptAnswers []dns.RR

	for i, rr := range response.Answer {
		recordType := rr.Header().Rrtype
		if _, dropped := h.dropRecordTypes[recordType]; !dropped {
			if keptAnswers != nil {
				keptAnswers = append(keptAnswers, rr)
			}
			continue
		}

		if keptAnswers == nil {
			keptAnswers = make([]dns.RR, 0, len(response.Answer))
			keptAnswers = append(keptAnswers, response.Answer[:i]...)
		}
		typeString := dns.TypeToString[recordType]
		h.metrics.RecordsDroppedInc(typeString)
		h.logger.Log("dropped " + typeString + " record of " +
			rr.Header().Name + " from response")
	}

	if keptAnswers == nil {
		return
	}
	response.Answer = keptAnswers
}
