package invoicing

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Simulator is a fixture-backed TaxAuthorityClient modeling eTIMS-style
// OSCU/VSCU behavior: invoice submission, credit notes, status lookup, and
// standard-code synchronization. Deterministic test control: any invoice
// line whose description contains "REJECT" is rejected by the authority;
// everything else is accepted synchronously.
type Simulator struct {
	mu        sync.Mutex
	invoices  map[string]AuthoritySubmissionStatus
	sequences map[string]int64
	counter   int
}

func NewSimulator() *Simulator {
	return &Simulator{invoices: map[string]AuthoritySubmissionStatus{}, sequences: map[string]int64{}}
}

func (s *Simulator) SubmitInvoice(_ context.Context, invoice InvoiceSubmission) (AuthorityInvoiceResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if invoice.InvoiceID == "" || invoice.SequenceNumber <= 0 {
		return AuthorityInvoiceResult{}, fmt.Errorf("invalid invoice submission")
	}
	if _, exists := s.sequences[invoice.InvoiceID]; exists {
		return AuthorityInvoiceResult{}, fmt.Errorf("duplicate invoice submission %s", invoice.InvoiceID)
	}
	s.counter++
	reference := fmt.Sprintf("ETIMS-%06d", s.counter)
	s.sequences[invoice.InvoiceID] = invoice.SequenceNumber
	for _, line := range invoice.Lines {
		if strings.Contains(line.Description, "REJECT") {
			s.invoices[reference] = AuthoritySubmissionStatus{Rejected: true, Reason: "line item rejected by authority validation"}
			return AuthorityInvoiceResult{AuthorityReference: reference, Accepted: false, RejectionReason: "line item rejected by authority validation"}, nil
		}
	}
	s.invoices[reference] = AuthoritySubmissionStatus{Accepted: true}
	return AuthorityInvoiceResult{AuthorityReference: reference, Accepted: true}, nil
}

func (s *Simulator) SubmitCreditNote(_ context.Context, creditNote CreditNoteSubmission) (AuthorityInvoiceResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if creditNote.InvoiceReference == "" {
		return AuthorityInvoiceResult{}, fmt.Errorf("credit note requires the original invoice reference")
	}
	if _, ok := s.invoices[creditNote.InvoiceReference]; !ok {
		return AuthorityInvoiceResult{}, fmt.Errorf("unknown invoice reference %s", creditNote.InvoiceReference)
	}
	s.counter++
	return AuthorityInvoiceResult{
		AuthorityReference: fmt.Sprintf("ETIMS-CN-%06d", s.counter),
		Accepted:           true,
	}, nil
}

func (s *Simulator) Status(_ context.Context, authorityReference string) (AuthoritySubmissionStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	status, ok := s.invoices[authorityReference]
	if !ok {
		return AuthoritySubmissionStatus{}, fmt.Errorf("unknown authority reference %s", authorityReference)
	}
	return status, nil
}

func (s *Simulator) FetchCodes(context.Context) (AuthorityCodes, error) {
	return AuthorityCodes{
		ProductCodes: []string{"ACQUIRING-SERVICE", "GATEWAY-SERVICE", "SOFTWARE-SERVICE"},
		TaxTypes:     []string{"VAT-16", "EXEMPT"},
		SyncedAt:     time.Now().UTC(),
	}, nil
}
