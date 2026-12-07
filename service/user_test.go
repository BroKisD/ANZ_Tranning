package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"

	servicemocks "anz-training/mocks/service"
	"anz-training/model"
	"anz-training/service"
)

func TestUserService_Create(t *testing.T) {
	boom := errors.New("boom")
	// setup scripts the repository for one case; find/insert are only expected
	// where the service is supposed to reach them.
	tests := []struct {
		name, email, userName string
		setup                 func(r *servicemocks.MockUserRepository)
		wantErr               error
	}{
		{"empty email", "", "Ann", func(*servicemocks.MockUserRepository) {}, model.ErrValidation},
		{"empty name", "a@b.co", "  ", func(*servicemocks.MockUserRepository) {}, model.ErrValidation},
		{"invalid email", "nope", "Ann", func(*servicemocks.MockUserRepository) {}, model.ErrValidation},
		{"email taken", "a@b.co", "Ann", func(r *servicemocks.MockUserRepository) {
			r.EXPECT().FindUserByEmail(mock.Anything, "a@b.co").Return(&model.User{}, nil).Once()
		}, model.ErrEmailTaken},
		{"lookup error", "a@b.co", "Ann", func(r *servicemocks.MockUserRepository) {
			r.EXPECT().FindUserByEmail(mock.Anything, "a@b.co").Return(nil, boom).Once()
		}, boom},
		{"insert error", "a@b.co", "Ann", func(r *servicemocks.MockUserRepository) {
			r.EXPECT().FindUserByEmail(mock.Anything, "a@b.co").Return(nil, model.ErrNotFound).Once()
			r.EXPECT().InsertUser(mock.Anything, mock.Anything).Return(boom).Once()
		}, boom},
		{"success", " A@B.co ", " Ann ", func(r *servicemocks.MockUserRepository) {
			r.EXPECT().FindUserByEmail(mock.Anything, "a@b.co").Return(nil, model.ErrNotFound).Once()
			r.EXPECT().InsertUser(mock.Anything, mock.MatchedBy(func(u *model.User) bool {
				return u.Email == "a@b.co" && u.Name == "Ann" && u.ID != ""
			})).Return(nil).Once()
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := servicemocks.NewMockUserRepository(t)
			tt.setup(repo)
			u, err := service.NewUserService(repo).Create(context.Background(), tt.email, tt.userName)
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			if tt.wantErr != nil {
				return
			}
			if u.Email != "a@b.co" || u.Name != "Ann" || u.ID == "" {
				t.Fatalf("created user = %+v", u)
			}
		})
	}
}

func TestUserService_GetByEmail_Normalizes(t *testing.T) {
	repo := servicemocks.NewMockUserRepository(t)
	repo.EXPECT().FindUserByEmail(mock.Anything, "a@b.co").Return(&model.User{Email: "a@b.co"}, nil).Once()
	if _, err := service.NewUserService(repo).GetByEmail(context.Background(), "  A@B.CO "); err != nil {
		t.Fatal(err)
	}
}
