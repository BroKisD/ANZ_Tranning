package service_test

import (
	"context"
	"errors"
	"testing"

	"go.uber.org/mock/gomock"

	"anz-training/model"
	"anz-training/service"
)

func TestUserService_Create(t *testing.T) {
	boom := errors.New("boom")
	var inserted *model.User // what the repository was asked to store
	// setup scripts the repository for one case; find/insert are only expected
	// where the service is supposed to reach them.
	tests := []struct {
		name, email, userName string
		setup                 func(r *service.MockUserRepository)
		wantErr               error
	}{
		{"empty email", "", "Ann", func(*service.MockUserRepository) {}, model.ErrValidation},
		{"empty name", "a@b.co", "  ", func(*service.MockUserRepository) {}, model.ErrValidation},
		{"invalid email", "nope", "Ann", func(*service.MockUserRepository) {}, model.ErrValidation},
		{"email taken", "a@b.co", "Ann", func(r *service.MockUserRepository) {
			r.EXPECT().FindUserByEmail(gomock.Any(), "a@b.co").Return(&model.User{}, nil)
		}, model.ErrEmailTaken},
		{"lookup error", "a@b.co", "Ann", func(r *service.MockUserRepository) {
			r.EXPECT().FindUserByEmail(gomock.Any(), "a@b.co").Return(nil, boom)
		}, boom},
		{"insert error", "a@b.co", "Ann", func(r *service.MockUserRepository) {
			r.EXPECT().FindUserByEmail(gomock.Any(), "a@b.co").Return(nil, model.ErrNotFound)
			r.EXPECT().InsertUser(gomock.Any(), gomock.Any()).Return(boom)
		}, boom},
		{"success", " A@B.co ", " Ann ", func(r *service.MockUserRepository) {
			r.EXPECT().FindUserByEmail(gomock.Any(), "a@b.co").Return(nil, model.ErrNotFound)
			r.EXPECT().InsertUser(gomock.Any(), gomock.Cond(func(u *model.User) bool {
				return u.Email == "a@b.co" && u.Name == "Ann" && u.ID != ""
			})).Do(func(_ context.Context, u *model.User) { inserted = u }).Return(nil)
		}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := service.NewMockUserRepository(gomock.NewController(t))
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
			if u != inserted {
				t.Fatalf("returned user %+v is not the one stored %+v", u, inserted)
			}
		})
	}
}

func TestUserService_GetByEmail_Normalizes(t *testing.T) {
	repo := service.NewMockUserRepository(gomock.NewController(t))
	repo.EXPECT().FindUserByEmail(gomock.Any(), "a@b.co").Return(&model.User{Email: "a@b.co"}, nil)
	if _, err := service.NewUserService(repo).GetByEmail(context.Background(), "  A@B.CO "); err != nil {
		t.Fatal(err)
	}
}
