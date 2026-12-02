package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"full_card/internal/cardholder"
	"full_card/internal/issuing"
)

type fakePartyStore struct {
	party cardholder.Party
	err   error
}

func (f *fakePartyStore) CreateParty(_ context.Context, input cardholder.CreatePartyInput) (cardholder.Party, error) {
	if f.err != nil {
		return cardholder.Party{}, f.err
	}
	party := f.party
	party.LegalName = input.LegalName
	if party.ID == "" {
		party.ID = "party-1"
		party.Type = input.Type
		party.KYCStatus = cardholder.KYCStatusPending
	}
	return party, nil
}

type fakeCardStore struct {
	card issuing.Card
	err  error
}

func (f *fakeCardStore) CreateCard(_ context.Context, input issuing.CreateCardInput) (issuing.Card, error) {
	if f.err != nil {
		return issuing.Card{}, f.err
	}
	card := f.card
	if card.ID == "" {
		card.ID = "card-1"
		card.Status = issuing.CardStatusPending
	}
	card.TokenRef = input.TokenRef
	return card, nil
}

func (f *fakeCardStore) UpdateCardStatus(_ context.Context, id string, status issuing.CardStatus) (issuing.Card, error) {
	if f.err != nil {
		return issuing.Card{}, f.err
	}
	card := f.card
	card.ID = id
	card.Status = status
	return card, nil
}

func (f *fakeCardStore) UpdateControls(_ context.Context, id string, controls issuing.Controls) (issuing.Card, error) {
	if f.err != nil {
		return issuing.Card{}, f.err
	}
	card := f.card
	card.ID = id
	card.Controls = controls
	return card, nil
}

type fakeAuthorizationReader struct {
	authorization issuing.Authorization
	err           error
}

func (f *fakeAuthorizationReader) GetAuthorization(_ context.Context, id string) (issuing.Authorization, error) {
	if f.err != nil {
		return issuing.Authorization{}, f.err
	}
	authorization := f.authorization
	authorization.ID = id
	return authorization, nil
}

func postJSON(t *testing.T, url string, payload []byte, idempotencyKey string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if idempotencyKey != "" {
		req.Header.Set("Idempotency-Key", idempotencyKey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	return resp
}

func TestCreatePartyEndpoint(t *testing.T) {
	s := &Server{parties: &fakePartyStore{}}
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	resp := postJSON(t, server.URL+"/api/v1/parties", []byte(`{"type":"INDIVIDUAL","legal_name":"Jane Example","country":"KE","resident":true}`), "")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected status 201, got %d", resp.StatusCode)
	}
	var party cardholder.Party
	if err := json.NewDecoder(resp.Body).Decode(&party); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if party.ID == "" || party.LegalName != "Jane Example" {
		t.Fatalf("unexpected party response: %+v", party)
	}
}

func TestCreatePartyValidationError(t *testing.T) {
	s := &Server{parties: &fakePartyStore{err: cardholder.ErrInvalidParty}}
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	resp := postJSON(t, server.URL+"/api/v1/parties", []byte(`{"type":"INDIVIDUAL"}`), "")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected status 422, got %d", resp.StatusCode)
	}
}

func TestCreateCardEndpoint(t *testing.T) {
	s := &Server{cards: &fakeCardStore{}}
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	payload := []byte(`{"program_id":"p1","party_id":"pa1","ledger_account_id":"la1","bin":"424242","last4":"1234","token_ref":"tok_1"}`)
	resp := postJSON(t, server.URL+"/api/v1/cards", payload, "019b32a1-4767-7000-8000-000000000001")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected status 201, got %d", resp.StatusCode)
	}
}

func TestCreateCardRequiresIdempotencyKey(t *testing.T) {
	s := &Server{cards: &fakeCardStore{}}
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	resp := postJSON(t, server.URL+"/api/v1/cards", []byte(`{}`), "")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d", resp.StatusCode)
	}
}

func TestFreezeCardEndpoint(t *testing.T) {
	s := &Server{cards: &fakeCardStore{}}
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	resp := postJSON(t, server.URL+"/api/v1/issuing/cards/card-1/freeze", nil, "019b32a1-4767-7000-8000-000000000001")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}
	var card issuing.Card
	if err := json.NewDecoder(resp.Body).Decode(&card); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if card.Status != issuing.CardStatusFrozen {
		t.Fatalf("unexpected card response: %+v", card)
	}
}

func TestFreezeCardConflict(t *testing.T) {
	s := &Server{cards: &fakeCardStore{err: issuing.ErrInvalidTransition}}
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	resp := postJSON(t, server.URL+"/api/v1/issuing/cards/card-1/freeze", nil, "019b32a1-4767-7000-8000-000000000001")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected status 409, got %d", resp.StatusCode)
	}
}

func TestGetAuthorizationEndpoint(t *testing.T) {
	s := &Server{authorizations: &fakeAuthorizationReader{authorization: issuing.Authorization{Status: issuing.AuthorizationStatusApproved, ResponseCode: "00"}}}
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	resp, err := http.Get(server.URL + "/api/v1/issuing/authorizations/auth-1")
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", resp.StatusCode)
	}
}

func TestGetAuthorizationNotFound(t *testing.T) {
	s := &Server{authorizations: &fakeAuthorizationReader{err: issuing.ErrNotFound}}
	server := httptest.NewServer(s.Routes())
	defer server.Close()

	resp, err := http.Get(server.URL + "/api/v1/issuing/authorizations/missing")
	if err != nil {
		t.Fatalf("perform request: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected status 404, got %d", resp.StatusCode)
	}
}
