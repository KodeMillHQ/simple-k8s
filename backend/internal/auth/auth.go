package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/kodemillhq/simple-k8s/internal/kstore"
	"github.com/kodemillhq/simple-k8s/internal/models"
)

const TokenPrefix = "k8se_"

type Service struct {
	st     *kstore.Store
	secret []byte
}

type Claims struct {
	UserID uuid.UUID `json:"uid"`
	Email  string    `json:"email"`
	jwt.RegisteredClaims
}

func NewService(st *kstore.Store, jwtSecret string) *Service {
	return &Service{st: st, secret: []byte(jwtSecret)}
}

func (s *Service) HashPassword(password string) (string, error) {
	b, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(b), err
}

func (s *Service) CheckPassword(hash, password string) error {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
}

func (s *Service) UserCount() int { return len(s.st.Users.List()) }

func (s *Service) Login(ctx context.Context, email, password string) (string, *models.User, error) {
	it, ok := s.st.Users.Get(kstore.UserName(email))
	if !ok {
		return "", nil, errors.New("invalid credentials")
	}
	sec, err := s.st.GetSecret(ctx, kstore.UserSecretName(it.Name))
	if err != nil || sec["password_hash"] == "" {
		return "", nil, errors.New("invalid credentials")
	}
	if !it.Spec.IsActive {
		return "", nil, errors.New("account disabled")
	}
	if err := s.CheckPassword(sec["password_hash"], password); err != nil {
		return "", nil, errors.New("invalid credentials")
	}
	u := s.BuildUser(it)
	token, err := s.issueToken(*u)
	if err != nil {
		return "", nil, err
	}
	return token, u, nil
}

func (s *Service) issueToken(u models.User) (string, error) {
	claims := Claims{
		UserID: u.ID,
		Email:  u.Email,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(12 * time.Hour)),
			IssuedAt:  jwt.NewNumericDate(time.Now()),
			Subject:   u.ID.String(),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(s.secret)
}

// IssueToken is used by the OIDC callback.
func (s *Service) IssueToken(u models.User) (string, error) { return s.issueToken(u) }

func (s *Service) ParseToken(tokenStr string) (*Claims, error) {
	t, err := jwt.ParseWithClaims(tokenStr, &Claims{}, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return s.secret, nil
	})
	if err != nil {
		return nil, err
	}
	claims, ok := t.Claims.(*Claims)
	if !ok || !t.Valid {
		return nil, errors.New("invalid token")
	}
	return claims, nil
}

func (s *Service) UserFromClaims(_ context.Context, claims *Claims) (*models.User, error) {
	it, ok := s.st.Users.ByUID(claims.UserID.String())
	if !ok {
		return nil, errors.New("unknown user")
	}
	if !it.Spec.IsActive {
		return nil, errors.New("account disabled")
	}
	return s.BuildUser(it), nil
}

// EffectiveRoles = directly assigned roles + roles mapped from the user's groups.
func (s *Service) EffectiveRoles(spec models.UserSpec) []models.RoleSpecNamed {
	want := map[string]bool{}
	for _, r := range spec.Roles {
		want[r] = true
	}
	var out []models.RoleSpecNamed
	for _, r := range s.st.Roles.List() {
		match := want[r.Name]
		if !match {
			for _, g := range r.Spec.OIDCGroups {
				for _, ug := range spec.Groups {
					if g == ug {
						match = true
					}
				}
			}
		}
		if match {
			out = append(out, models.RoleSpecNamed{Name: r.Name, RoleSpec: r.Spec})
		}
	}
	return out
}

func (s *Service) BuildUser(it kstore.Item[models.UserSpec]) *models.User {
	u := &models.User{
		ID: it.ID(), Email: it.Spec.Email, DisplayName: it.Spec.DisplayName,
		IsActive: it.Spec.IsActive, Groups: it.Spec.Groups,
		Roles: []string{}, Permissions: []string{},
	}
	perms := map[string]bool{}
	for _, r := range s.EffectiveRoles(it.Spec) {
		u.Roles = append(u.Roles, r.Name)
		for _, p := range r.Permissions {
			perms[p] = true
		}
	}
	for p := range perms {
		u.Permissions = append(u.Permissions, p)
	}
	sort.Strings(u.Permissions)
	sort.Strings(u.Roles)
	if len(it.Spec.AppGrants) > 0 {
		u.AppPermissions = map[string][]string{}
		for _, g := range it.Spec.AppGrants {
			role, ok := s.st.Roles.Get(g.Role)
			if !ok {
				continue
			}
			for p := range AppPermissions {
				for _, held := range role.Spec.Permissions {
					if permMatch(held, p) {
						u.AppPermissions[g.App] = appendUnique(u.AppPermissions[g.App], p)
						break
					}
				}
			}
		}
	}
	return u
}

func appendUnique(ss []string, v string) []string {
	for _, s := range ss {
		if s == v {
			return ss
		}
	}
	return append(ss, v)
}

func (s *Service) HasPermission(u *models.User, code string) bool {
	for _, p := range u.Permissions {
		if permMatch(p, code) {
			return true
		}
	}
	return false
}

// HasAppPermission checks a global grant first, then a per-application grant.
func (s *Service) HasAppPermission(u *models.User, app, code string) bool {
	if s.HasPermission(u, code) {
		return true
	}
	for _, key := range []string{app, "*"} {
		for _, p := range u.AppPermissions[key] {
			if p == code {
				return true
			}
			// manage implies sync and read; sync implies read
			if p == "apps:manage" && (code == "apps:sync" || code == "apps:read") {
				return true
			}
			if p == "apps:sync" && code == "apps:read" {
				return true
			}
		}
	}
	return false
}

func (s *Service) Register(ctx context.Context, email, displayName, password string, roleNames []string) (*models.User, error) {
	email = strings.TrimSpace(email)
	if email == "" || password == "" {
		return nil, errors.New("email and password required")
	}
	hash, err := s.HashPassword(password)
	if err != nil {
		return nil, err
	}
	if displayName == "" {
		displayName = email
	}
	name := kstore.UserName(email)
	it, err := s.st.Users.Create(ctx, name, models.UserSpec{Email: email, DisplayName: displayName, IsActive: true, Roles: roleNames})
	if err != nil {
		return nil, err
	}
	if err := s.st.PutSecret(ctx, kstore.UserSecretName(name), map[string]string{"password_hash": hash}); err != nil {
		_ = s.st.Users.Delete(ctx, name)
		return nil, err
	}
	return s.BuildUser(it), nil
}

func (s *Service) SetPassword(ctx context.Context, crName, password string) error {
	hash, err := s.HashPassword(password)
	if err != nil {
		return err
	}
	return s.st.PutSecret(ctx, kstore.UserSecretName(crName), map[string]string{"password_hash": hash})
}

// tokenUser authenticates an API token ("k8se_...").
func (s *Service) tokenUser(plain string) (*models.User, error) {
	h := kstore.HashToken(plain)
	for _, t := range s.st.Tokens.List() {
		if t.Spec.TokenHash != h {
			continue
		}
		if t.Spec.ExpiresAt != "" {
			if exp, err := time.Parse(time.RFC3339, t.Spec.ExpiresAt); err == nil && time.Now().After(exp) {
				return nil, errors.New("token expired")
			}
		}
		owner, ok := s.st.Users.Get(kstore.UserName(t.Spec.Owner))
		if !ok || !owner.Spec.IsActive {
			return nil, errors.New("token owner is gone or disabled")
		}
		u := &models.User{
			ID: t.ID(), Email: "token:" + t.Spec.Name, DisplayName: "token " + t.Spec.Name,
			IsActive: true, IsToken: true, Roles: []string{}, Permissions: []string{},
		}
		perms := map[string]bool{}
		for _, rn := range t.Spec.Roles {
			if r, ok := s.st.Roles.Get(rn); ok {
				u.Roles = append(u.Roles, rn)
				for _, p := range r.Spec.Permissions {
					perms[p] = true
				}
			}
		}
		for p := range perms {
			u.Permissions = append(u.Permissions, p)
		}
		sort.Strings(u.Permissions)
		return u, nil
	}
	return nil, errors.New("invalid token")
}

type ctxKey int

const userCtxKey ctxKey = 1

func WithUser(ctx context.Context, u *models.User) context.Context {
	return context.WithValue(ctx, userCtxKey, u)
}

func UserFromContext(ctx context.Context) (*models.User, bool) {
	u, ok := ctx.Value(userCtxKey).(*models.User)
	return u, ok
}

func Middleware(s *Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hdr := r.Header.Get("Authorization")
			if hdr == "" || !strings.HasPrefix(hdr, "Bearer ") {
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
			raw := strings.TrimPrefix(hdr, "Bearer ")
			var u *models.User
			var err error
			if strings.HasPrefix(raw, TokenPrefix) {
				u, err = s.tokenUser(raw)
			} else {
				var claims *Claims
				if claims, err = s.ParseToken(raw); err == nil {
					u, err = s.UserFromClaims(r.Context(), claims)
				}
			}
			if err != nil || u == nil {
				http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
				return
			}
			next.ServeHTTP(w, r.WithContext(WithUser(r.Context(), u)))
		})
	}
}

func RequirePermission(s *Service, perm string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u, ok := UserFromContext(r.Context())
			if !ok || !s.HasPermission(u, perm) {
				http.Error(w, `{"error":"forbidden"}`, http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// AuthenticateToken validates an API token string (exported for tests/tools).
func (s *Service) AuthenticateToken(plain string) (*models.User, error) { return s.tokenUser(plain) }
