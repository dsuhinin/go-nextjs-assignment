package service_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/kontrora/escrow-service/internal/apperr"
	"github.com/kontrora/escrow-service/internal/model"
	"github.com/kontrora/escrow-service/internal/repository"
	"github.com/kontrora/escrow-service/internal/service"
	"github.com/kontrora/escrow-service/internal/service/mocks"
)

func TestCreateEscrow_Ok(t *testing.T) {
	repo := mocks.NewMockRepositoryProvider(gomock.NewController(t))
	svc := service.New(repo)

	repo.EXPECT().Create(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, e *model.Escrow) (*model.Escrow, error) {
			return e, nil
		},
	)

	got, err := svc.CreateEscrow(context.Background(), model.CreateEscrowRequest{
		ProjectID:          "p",
		ClientID:           "c",
		ContractorID:       "k",
		TotalMilestones:    3,
		AmountPerMilestone: 10000,
	})
	require.NoError(t, err)

	assert.NotEmpty(t, got.ID)
	assert.False(t, got.CreatedAt.IsZero())
	assert.Equal(t, "p", got.ProjectID)
	assert.Equal(t, "c", got.ClientID)
	assert.Equal(t, "k", got.ContractorID)
	assert.Equal(t, 3, got.TotalMilestones)
	assert.Equal(t, 0, got.MilestonesApproved)
	assert.Equal(t, 0, got.MilestonesClaimed)
	assert.Equal(t, int64(10000), got.AmountPerMilestone)
	assert.Equal(t, model.StatusActive, got.Status)
}

func TestCreateEscrow_Error(t *testing.T) {
	tests := []struct {
		name string
		req  model.CreateEscrowRequest
	}{
		{
			name: "missing project",
			req: model.CreateEscrowRequest{
				ClientID:           "c",
				ContractorID:       "k",
				TotalMilestones:    1,
				AmountPerMilestone: 1,
			},
		},
		{
			name: "missing client",
			req: model.CreateEscrowRequest{
				ProjectID:          "p",
				ContractorID:       "k",
				TotalMilestones:    1,
				AmountPerMilestone: 1,
			},
		},
		{
			name: "missing contractor",
			req: model.CreateEscrowRequest{
				ProjectID:          "p",
				ClientID:           "c",
				TotalMilestones:    1,
				AmountPerMilestone: 1,
			},
		},
		{
			name: "zero milestones",
			req: model.CreateEscrowRequest{
				ProjectID:          "p",
				ClientID:           "c",
				ContractorID:       "k",
				TotalMilestones:    0,
				AmountPerMilestone: 1,
			},
		},
		{
			name: "negative amount",
			req: model.CreateEscrowRequest{
				ProjectID:          "p",
				ClientID:           "c",
				ContractorID:       "k",
				TotalMilestones:    1,
				AmountPerMilestone: -5,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := mocks.NewMockRepositoryProvider(gomock.NewController(t))
			svc := service.New(repo)

			_, err := svc.CreateEscrow(context.Background(), tt.req)
			var ae *apperr.Error
			require.ErrorAs(t, err, &ae)
			assert.Equal(t, http.StatusBadRequest, ae.Status)
			assert.Equal(t, "bad_request", ae.Code)
		})
	}
}

func TestGetEscrow_Ok(t *testing.T) {
	repo := mocks.NewMockRepositoryProvider(gomock.NewController(t))
	svc := service.New(repo)

	repo.EXPECT().GetByID(gomock.Any(), "esc-1").Return(
		&model.Escrow{
			ID: "esc-1",
		},
		nil,
	)

	got, err := svc.GetEscrow(context.Background(), "esc-1")
	require.NoError(t, err)
	assert.Equal(t, "esc-1", got.ID)
}

func TestGetEscrow_Error(t *testing.T) {
	tests := []struct {
		name       string
		repoRet    *model.Escrow
		repoErr    error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "not found",
			repoRet:    nil,
			repoErr:    nil,
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
		{
			name:       "repo failure",
			repoRet:    nil,
			repoErr:    assert.AnError,
			wantStatus: http.StatusInternalServerError,
			wantCode:   "internal",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := mocks.NewMockRepositoryProvider(gomock.NewController(t))
			svc := service.New(repo)

			repo.EXPECT().GetByID(gomock.Any(), "esc-1").Return(tt.repoRet, tt.repoErr)

			_, err := svc.GetEscrow(context.Background(), "esc-1")
			var ae *apperr.Error
			require.ErrorAs(t, err, &ae)
			assert.Equal(t, tt.wantStatus, ae.Status)
			assert.Equal(t, tt.wantCode, ae.Code)
		})
	}
}

func TestApproveMilestone_Ok(t *testing.T) {
	tests := []struct {
		name         string
		escrow       *model.Escrow
		wantApproved int
		wantStatus   model.Status
		wantFilter   string
	}{
		{
			name: "first approval",
			escrow: &model.Escrow{
				ID:                 "esc-1",
				ClientID:           "client-1",
				TotalMilestones:    3,
				MilestonesApproved: 0,
				Status:             model.StatusActive,
			},
			wantApproved: 1,
			wantStatus:   model.StatusActive,
			wantFilter:   "milestones_approved=eq.0",
		},
		{
			name: "final approval stays active until claimed",
			escrow: &model.Escrow{
				ID:                 "esc-1",
				ClientID:           "client-1",
				TotalMilestones:    3,
				MilestonesApproved: 2,
				Status:             model.StatusActive,
			},
			wantApproved: 3,
			wantStatus:   model.StatusActive,
			wantFilter:   "milestones_approved=eq.2",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := mocks.NewMockRepositoryProvider(gomock.NewController(t))
			svc := service.New(repo)

			repo.EXPECT().GetByID(gomock.Any(), "esc-1").Return(tt.escrow, nil)
			repo.EXPECT().UpdateConditional(gomock.Any(), gomock.Any(), tt.wantFilter, "status=eq.active").DoAndReturn(
				func(_ context.Context, e *model.Escrow, _ ...string) (*model.Escrow, error) {
					return e, nil
				},
			)

			got, err := svc.ApproveMilestone(context.Background(), "esc-1", "client-1")
			require.NoError(t, err)
			assert.Equal(t, tt.wantApproved, got.MilestonesApproved)
			assert.Equal(t, tt.wantStatus, got.Status)
		})
	}
}

func TestApproveMilestone_Error(t *testing.T) {
	tests := []struct {
		name       string
		escrow     *model.Escrow
		getErr     error
		caller     string
		update     func(_ context.Context, e *model.Escrow, _ ...string) (*model.Escrow, error)
		wantStatus int
		wantCode   string
	}{
		{
			name:       "not found",
			escrow:     nil,
			caller:     "client-1",
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
		{
			name:       "repo failure on get",
			escrow:     nil,
			getErr:     assert.AnError,
			caller:     "client-1",
			wantStatus: http.StatusInternalServerError,
			wantCode:   "internal",
		},
		{
			name: "forbidden: not the client",
			escrow: &model.Escrow{
				ID:              "esc-1",
				ClientID:        "client-1",
				TotalMilestones: 3,
				Status:          model.StatusActive,
			},
			caller:     "someone-else",
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
		{
			name: "conflict: all approved",
			escrow: &model.Escrow{
				ID:                 "esc-1",
				ClientID:           "client-1",
				TotalMilestones:    3,
				MilestonesApproved: 3,
				Status:             model.StatusActive,
			},
			caller:     "client-1",
			wantStatus: http.StatusConflict,
			wantCode:   "conflict",
		},
		{
			name: "bad request: escrow not active",
			escrow: &model.Escrow{
				ID:                 "esc-1",
				ClientID:           "client-1",
				TotalMilestones:    3,
				MilestonesApproved: 0,
				Status:             model.StatusCancelled,
			},
			caller:     "client-1",
			wantStatus: http.StatusBadRequest,
			wantCode:   "bad_request",
		},
		{
			name: "conflict: lost the race",
			escrow: &model.Escrow{
				ID:                 "esc-1",
				ClientID:           "client-1",
				TotalMilestones:    3,
				MilestonesApproved: 0,
				Status:             model.StatusActive,
			},
			caller: "client-1",
			update: func(context.Context, *model.Escrow, ...string) (*model.Escrow, error) {
				return nil, repository.ErrConflict
			},
			wantStatus: http.StatusConflict,
			wantCode:   "conflict",
		},
		{
			name: "repo failure on update",
			escrow: &model.Escrow{
				ID:                 "esc-1",
				ClientID:           "client-1",
				TotalMilestones:    3,
				MilestonesApproved: 0,
				Status:             model.StatusActive,
			},
			caller: "client-1",
			update: func(context.Context, *model.Escrow, ...string) (*model.Escrow, error) {
				return nil, assert.AnError
			},
			wantStatus: http.StatusInternalServerError,
			wantCode:   "internal",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := mocks.NewMockRepositoryProvider(gomock.NewController(t))
			svc := service.New(repo)

			repo.EXPECT().GetByID(gomock.Any(), "esc-1").Return(tt.escrow, tt.getErr)
			if tt.update != nil {
				repo.EXPECT().UpdateConditional(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(tt.update)
			}

			_, err := svc.ApproveMilestone(context.Background(), "esc-1", tt.caller)
			var ae *apperr.Error
			require.ErrorAs(t, err, &ae)
			assert.Equal(t, tt.wantStatus, ae.Status)
			assert.Equal(t, tt.wantCode, ae.Code)
		})
	}
}

func TestClaimMilestone_Ok(t *testing.T) {
	repo := mocks.NewMockRepositoryProvider(gomock.NewController(t))
	svc := service.New(repo)

	repo.EXPECT().ClaimMilestone(gomock.Any(), "esc-1", "contractor-1", 2).Return(
		&model.Escrow{
			ID:                 "esc-1",
			ContractorID:       "contractor-1",
			TotalMilestones:    3,
			MilestonesApproved: 2,
			MilestonesClaimed:  2,
			Status:             model.StatusActive,
		},
		nil,
	)

	got, err := svc.ClaimMilestone(context.Background(), "esc-1", "contractor-1", 2)
	require.NoError(t, err)
	assert.Equal(t, 2, got.MilestonesClaimed)
}

func TestClaimMilestone_Error(t *testing.T) {
	tests := []struct {
		name       string
		repoErr    error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "not found",
			repoErr:    repository.ErrNotFound,
			wantStatus: http.StatusNotFound,
			wantCode:   "not_found",
		},
		{
			name:       "forbidden: not the contractor",
			repoErr:    repository.ErrForbidden,
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
		{
			name:       "bad request: escrow not active",
			repoErr:    repository.ErrNotActive,
			wantStatus: http.StatusBadRequest,
			wantCode:   "bad_request",
		},
		{
			name:       "conflict: nothing approved",
			repoErr:    repository.ErrInvalidState,
			wantStatus: http.StatusConflict,
			wantCode:   "conflict",
		},
		{
			name:       "conflict: already claimed",
			repoErr:    repository.ErrConflict,
			wantStatus: http.StatusConflict,
			wantCode:   "conflict",
		},
		{
			name:       "repo failure",
			repoErr:    assert.AnError,
			wantStatus: http.StatusInternalServerError,
			wantCode:   "internal",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := mocks.NewMockRepositoryProvider(gomock.NewController(t))
			svc := service.New(repo)

			repo.EXPECT().ClaimMilestone(gomock.Any(), "esc-1", "contractor-1", 2).Return(nil, tt.repoErr)

			_, err := svc.ClaimMilestone(context.Background(), "esc-1", "contractor-1", 2)
			var ae *apperr.Error
			require.ErrorAs(t, err, &ae)
			assert.Equal(t, tt.wantStatus, ae.Status)
			assert.Equal(t, tt.wantCode, ae.Code)
		})
	}
}
