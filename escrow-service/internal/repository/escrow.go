package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/kontrora/escrow-service/internal/model"
)

// ErrConflict means a conditional update matched zero rows (lost the race).
var ErrConflict = errors.New("concurrent modification conflict")

// Repository handles persistence of Escrow records via Supabase REST API.
type Repository struct {
	baseURL string
	apiKey  string
	client  *http.Client
}

// New creates a Repository backed by the given Supabase project.
func New(supabaseURL, serviceRoleKey string) *Repository {
	return &Repository{
		baseURL: strings.TrimRight(supabaseURL, "/") + "/rest/v1",
		apiKey:  serviceRoleKey,
		client:  &http.Client{Timeout: 10 * time.Second},
	}
}

func (r *Repository) do(req *http.Request) (*http.Response, error) {
	req.Header.Set("apikey", r.apiKey)
	req.Header.Set("Authorization", "Bearer "+r.apiKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Prefer", "return=representation")
	return r.client.Do(req)
}

// Create inserts a new escrow row and returns the created record.
func (r *Repository) Create(ctx context.Context, e *model.Escrow) (*model.Escrow, error) {
	body, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.baseURL+"/escrows", strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}

	resp, err := r.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("create escrow: unexpected status %d: %s", resp.StatusCode, string(b))
	}

	var created []model.Escrow
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		return nil, err
	}
	if len(created) == 0 {
		return nil, fmt.Errorf("create escrow: empty response")
	}
	return &created[0], nil
}

// GetByID fetches a single escrow by primary key.
func (r *Repository) GetByID(ctx context.Context, id string) (*model.Escrow, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		r.baseURL+"/escrows?id=eq."+url.QueryEscape(id)+"&limit=1", nil)
	if err != nil {
		return nil, err
	}

	resp, err := r.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	var rows []model.Escrow
	if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil // caller checks for nil → 404
	}
	return &rows[0], nil
}

// UpdateConditional patches an escrow only when the given filters still match.
// filters are PostgREST query fragments such as "milestones_approved=eq.2".
// Returns ErrConflict when zero rows were updated (another writer won the race).
//
// NOTE: A bare SELECT … FOR UPDATE SKIP LOCKED outside a transaction does NOT
// provide this guarantee — row locks are released when that statement ends.
// Claiming work must be a durable write (or hold the lock for the whole txn).
func (r *Repository) UpdateConditional(ctx context.Context, e *model.Escrow, filters ...string) (*model.Escrow, error) {
	body, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}

	q := []string{"id=eq." + url.QueryEscape(e.ID)}
	q = append(q, filters...)
	endpoint := r.baseURL + "/escrows?" + strings.Join(q, "&")

	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, endpoint, strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}

	resp, err := r.do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusNoContent {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("update escrow: unexpected status %d: %s", resp.StatusCode, string(b))
	}

	// Prefer: return=representation → empty array means no row matched the filters.
	if resp.StatusCode == http.StatusNoContent {
		return nil, ErrConflict
	}

	var rows []model.Escrow
	if err := json.NewDecoder(resp.Body).Decode(&rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, ErrConflict
	}
	return &rows[0], nil
}
