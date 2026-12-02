package payouts

import (
	"context"
	"encoding/xml"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/shopspring/decimal"
)

// Pacs008 is the ISO 20022-shaped credit transfer initiation model used for
// PesaLink payouts. Field names follow pacs.008 FIToFICustomerCreditTransfer
// semantics rather than full schema fidelity — production certification
// requires participant documentation that lives behind the adapter.
type Pacs008 struct {
	XMLName          xml.Name        `xml:"FIToFICustomerCreditTransfer"`
	MessageID        string          `xml:"GrpHdr>MsgId"`
	CreationDateTime time.Time       `xml:"GrpHdr>CreDtTm"`
	NumberOfPayments int             `xml:"GrpHdr>NbOfTxs"`
	EndToEndID       string          `xml:"CdtTrfTxInf>PmtId>EndToEndId"`
	Amount           decimal.Decimal `xml:"CdtTrfTxInf>IntrBkSttlmAmt"`
	Currency         string          `xml:"CdtTrfTxInf>IntrBkSttlmAmtCcy,attr"`
	DebtorAccount    string          `xml:"CdtTrfTxInf>DbtrAcct>Id>IBAN"`
	CreditorBank     string          `xml:"CdtTrfTxInf>CdtrAgt>FinInstnId>BICFI"`
	CreditorAccount  string          `xml:"CdtTrfTxInf>CdtrAcct>Id>IBAN"`
	CreditorName     string          `xml:"CdtTrfTxInf>Cdtr>Nm"`
	RemittanceInfo   string          `xml:"CdtTrfTxInf>RmtInf>Ustrd"`
}

// Pacs002 is the ISO 20022-shaped payment status report model mapped from
// provider callbacks and polling responses.
type Pacs002 struct {
	XMLName           xml.Name `xml:"FIToFIPaymentStatusReport"`
	OriginalMessageID string   `xml:"OrgnlGrpInf>OrgnlMsgId"`
	EndToEndID        string   `xml:"TxInfAndSts>OrgnlEndToEndId"`
	TransactionStatus string   `xml:"TxInfAndSts>TxSts"`
	StatusReason      string   `xml:"TxInfAndSts>StsRsnInf>Rsn>Prtry"`
}

// pacs.002 transaction status codes relevant to payout orchestration.
const (
	Pacs002AcceptedSettlementInProcess = "ACSP"
	Pacs002AcceptedSettlementCompleted = "ACSC"
	Pacs002Rejected                    = "RJCT"
	Pacs002Pending                     = "PDNG"
)

func statusFromPacs002(report Pacs002) RailStatus {
	switch report.TransactionStatus {
	case Pacs002AcceptedSettlementCompleted:
		return RailStatus{Settled: true}
	case Pacs002Rejected:
		return RailStatus{Failed: true, FailureReason: report.StatusReason}
	default:
		return RailStatus{}
	}
}

// PesaLinkClient is the rail transport port: initiate pacs.008 credit
// transfers and poll or receive pacs.002 status reports. Live integration
// requires participant access; the simulator implements the same port.
type PesaLinkClient interface {
	Initiate(ctx context.Context, message Pacs008) (Pacs002, error)
	FetchStatus(ctx context.Context, endToEndID string) (Pacs002, error)
}

// PesaLinkRail adapts the orchestration Rail interface onto pacs.008/pacs.002
// initiation and status mapping.
type PesaLinkRail struct {
	client        PesaLinkClient
	debtorAccount string
}

func NewPesaLinkRail(client PesaLinkClient, debtorAccount string) *PesaLinkRail {
	return &PesaLinkRail{client: client, debtorAccount: debtorAccount}
}

func (r *PesaLinkRail) Name() string { return "PESALINK" }

func (r *PesaLinkRail) Submit(ctx context.Context, payout Payout) (RailSubmission, error) {
	message := Pacs008{
		MessageID:        payout.IdempotencyKey,
		CreationDateTime: time.Now().UTC(),
		NumberOfPayments: 1,
		EndToEndID:       payout.ID,
		Amount:           payout.Amount,
		Currency:         payout.AssetCode,
		DebtorAccount:    r.debtorAccount,
		CreditorBank:     stringDestination(payout.Destination, "bank_code"),
		CreditorAccount:  stringDestination(payout.Destination, "account_number"),
		CreditorName:     stringDestination(payout.Destination, "account_name"),
		RemittanceInfo:   stringDestination(payout.Destination, "narrative"),
	}
	report, err := r.client.Initiate(ctx, message)
	if err != nil {
		return RailSubmission{}, err
	}
	if report.TransactionStatus == Pacs002Rejected {
		return RailSubmission{ProviderReference: report.EndToEndID, Accepted: false, FailureReason: report.StatusReason}, nil
	}
	return RailSubmission{ProviderReference: report.EndToEndID, Accepted: true}, nil
}

func (r *PesaLinkRail) Status(ctx context.Context, providerReference string) (RailStatus, error) {
	report, err := r.client.FetchStatus(ctx, providerReference)
	if err != nil {
		return RailStatus{}, err
	}
	return statusFromPacs002(report), nil
}

func stringDestination(destination map[string]any, key string) string {
	if value, ok := destination[key].(string); ok {
		return value
	}
	return ""
}

// PesaLinkSimulator is a deterministic in-memory PesaLinkClient for tests and
// local development. Settlement behavior is derived from the creditor account
// number so test scenarios are reproducible: accounts containing "REJECT" are
// rejected at initiation, accounts containing "PENDING" never settle, and
// everything else settles on the first status poll.
type PesaLinkSimulator struct {
	mu       sync.Mutex
	messages map[string]Pacs008
	statuses map[string]string
}

func NewPesaLinkSimulator() *PesaLinkSimulator {
	return &PesaLinkSimulator{messages: map[string]Pacs008{}, statuses: map[string]string{}}
}

func (s *PesaLinkSimulator) Initiate(_ context.Context, message Pacs008) (Pacs002, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if message.EndToEndID == "" || !message.Amount.IsPositive() {
		return Pacs002{}, fmt.Errorf("invalid pacs.008 initiation")
	}
	if _, exists := s.messages[message.EndToEndID]; exists {
		return Pacs002{}, fmt.Errorf("duplicate end-to-end id %s", message.EndToEndID)
	}
	s.messages[message.EndToEndID] = message
	status := Pacs002AcceptedSettlementInProcess
	reason := ""
	switch {
	case strings.Contains(message.CreditorAccount, "REJECT"):
		status = Pacs002Rejected
		reason = "creditor account rejected by participant"
	case strings.Contains(message.CreditorAccount, "PENDING"):
		status = Pacs002Pending
	}
	s.statuses[message.EndToEndID] = status
	return Pacs002{
		OriginalMessageID: message.MessageID,
		EndToEndID:        message.EndToEndID,
		TransactionStatus: status,
		StatusReason:      reason,
	}, nil
}

func (s *PesaLinkSimulator) FetchStatus(_ context.Context, endToEndID string) (Pacs002, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	message, ok := s.messages[endToEndID]
	if !ok {
		return Pacs002{}, fmt.Errorf("unknown end-to-end id %s", endToEndID)
	}
	status := s.statuses[endToEndID]
	reason := ""
	if status == Pacs002Rejected {
		reason = "creditor account rejected by participant"
	} else if status != Pacs002Pending {
		// ACSP settles on first poll; deterministic for tests.
		status = Pacs002AcceptedSettlementCompleted
		s.statuses[endToEndID] = status
	}
	return Pacs002{
		OriginalMessageID: message.MessageID,
		EndToEndID:        endToEndID,
		TransactionStatus: status,
		StatusReason:      reason,
	}, nil
}

// FailInitiate marks an end-to-end id as rejected mid-flight, for tests that
// need a submission accepted then failed by the provider.
func (s *PesaLinkSimulator) FailInitiate(endToEndID, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.statuses[endToEndID] = Pacs002Rejected
	_ = reason
}
