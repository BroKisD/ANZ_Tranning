package handler_test

import (
	"anz-training/handler"
	handlermocks "anz-training/mocks/handler"
	"anz-training/model"
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/mock"
)

func TestHandler_Create(t *testing.T) {
	t.Run("Success - 201 Created", func(t *testing.T) {
		mockSvc := handlermocks.NewMockUserService(t)
		mockSvc.EXPECT().Create(mock.Anything, "test@example.com", "Test User").
			Return(&model.User{Email: "test@example.com", Name: "Test User"}, nil).Once()

		handler := handler.NewUserHandler(mockSvc)

		reqBody := map[string]string{"email": "test@example.com", "name": "Test User"}
		body, _ := json.Marshal(reqBody)

		req := httptest.NewRequest(http.MethodPost, "/users", bytes.NewBuffer(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		handler.Create(rec, req)

		if rec.Code != http.StatusCreated {
			t.Errorf("expected status %d, got %d", http.StatusCreated, rec.Code)
		}
	})

	t.Run("Failure - 409 Conflict (Email Taken)", func(t *testing.T) {
		mockSvc := handlermocks.NewMockUserService(t)
		mockSvc.EXPECT().Create(mock.Anything, "existing@example.com", "User").Return(nil, model.ErrEmailTaken).Once()

		handler := handler.NewUserHandler(mockSvc)

		reqBody := map[string]string{"email": "existing@example.com", "name": "User"}
		body, _ := json.Marshal(reqBody)

		req := httptest.NewRequest(http.MethodPost, "/users", bytes.NewBuffer(body))
		rec := httptest.NewRecorder()

		handler.Create(rec, req)

		if rec.Code != http.StatusConflict {
			t.Errorf("expected status %d, got %d", http.StatusConflict, rec.Code)
		}
	})
}

func TestHandler_Get(t *testing.T) {
	t.Run("Success - 200 OK", func(t *testing.T) {
		mockSvc := handlermocks.NewMockUserService(t)
		mockSvc.EXPECT().GetByEmail(mock.Anything, "test@example.com").Return(&model.User{Email: "test@example.com", Name: "Found User"}, nil).Once()

		handler := handler.NewUserHandler(mockSvc)

		req := httptest.NewRequest(http.MethodGet, "/users?email=test@example.com", nil)
		rec := httptest.NewRecorder()

		handler.Get(rec, req)

		if rec.Code != http.StatusOK {
			t.Errorf("expected status %d, got %d", http.StatusOK, rec.Code)
		}
	})

	t.Run("Failure - 404 Not Found", func(t *testing.T) {
		mockSvc := handlermocks.NewMockUserService(t)
		mockSvc.EXPECT().GetByEmail(mock.Anything, "notfound@example.com").Return(nil, model.ErrNotFound).Once()

		handler := handler.NewUserHandler(mockSvc)

		req := httptest.NewRequest(http.MethodGet, "/users?email=notfound@example.com", nil)
		rec := httptest.NewRecorder()

		handler.Get(rec, req)

		if rec.Code != http.StatusNotFound {
			t.Errorf("expected status %d, got %d", http.StatusNotFound, rec.Code)
		}
	})
}
