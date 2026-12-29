package auth

import (
	"errors"
	"net/http"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/jackc/pgx/v5"
)

func (a *Auth) getSession(w http.ResponseWriter, r *http.Request) {
	token := a.tokenFromCookie(r)
	if token == "" {
		writeJSON(w, http.StatusOK, nil)
		return
	}
	sum := sha256Token(token)
	session, err := a.q().GetAuthSessionByHash(r.Context(), sum)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !session.ExpiresAt.After(clock.Now())) {
		writeJSON(w, http.StatusOK, nil)
		return
	}
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	user, err := a.q().GetUserByID(r.Context(), session.UserID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && user.Banned) {
		writeJSON(w, http.StatusOK, nil)
		return
	}
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Session sessionJSON `json:"session"`
		User    userJSON    `json:"user"`
	}{
		Session: sessionJSON{
			ExpiresAt: iso(session.ExpiresAt),
			CreatedAt: iso(session.CreatedAt),
			UpdatedAt: iso(session.UpdatedAt),
			IP:        session.IpAddress,
			UA:        session.UserAgent,
			UserID:    session.UserID,
			ID:        session.ID,
		},
		User: userView(user),
	})
}

type sessionJSON struct {
	ExpiresAt    string  `json:"expiresAt"`
	CreatedAt    string  `json:"createdAt"`
	UpdatedAt    string  `json:"updatedAt"`
	IP           *string `json:"ipAddress"`
	UA           *string `json:"userAgent"`
	UserID       string  `json:"userId"`
	Impersonated *string `json:"impersonatedBy"`
	ID           string  `json:"id"`
}

func (a *Auth) signIn(w http.ResponseWriter, r *http.Request) {
	body, ok := a.readObject(w, r)
	if !ok {
		return
	}
	email, isStr := strField(body, "email")
	if !isStr || !validEmail(email) {
		writeMsg(w, http.StatusBadRequest, apperr.CodeInvalidEmail, "Invalid email")
		return
	}
	email = lowerEmail(email)
	password, passwordOK := strField(body, "password")
	user, err := a.q().GetUserByEmail(r.Context(), email)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, verr := Verify(r.Context(), password, dummyPHC); verr != nil {
			a.writeErr(w, r, verr)
			return
		}
		writeMsg(w, http.StatusUnauthorized, apperr.CodeInvalidEmailOrPassword, "Invalid email or password")
		return
	}
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	if !passwordOK {
		if _, verr := Verify(r.Context(), "x", dummyPHC); verr != nil {
			a.writeErr(w, r, verr)
			return
		}
		writeMsg(w, http.StatusUnauthorized, apperr.CodeInvalidEmailOrPassword, "Invalid email or password")
		return
	}
	match, err := Verify(r.Context(), password, user.PasswordHash)
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	if !match {
		writeMsg(w, http.StatusUnauthorized, apperr.CodeInvalidEmailOrPassword, "Invalid email or password")
		return
	}
	if user.Banned {
		writeMsg(w, http.StatusForbidden, apperr.CodeBannedUser, "You have been banned from this application. Please contact support if you believe this is an error.")
		return
	}
	if err := a.issueSession(r.Context(), w, r, user.ID); err != nil {
		a.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Redirect bool     `json:"redirect"`
		User     userJSON `json:"user"`
	}{Redirect: false, User: userView(user)})
}

func (a *Auth) signOut(w http.ResponseWriter, r *http.Request) {
	token := a.tokenFromCookie(r)
	if token != "" {
		session, err := a.q().GetAuthSessionByHash(r.Context(), sha256Token(token))
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			a.writeErr(w, r, err)
			return
		}
		if err == nil {
			if err := a.q().DeleteAuthSession(r.Context(), session.ID); err != nil {
				a.writeErr(w, r, err)
				return
			}
		}
	}
	a.setCookie(w, "", true)
	writeJSON(w, http.StatusOK, struct {
		Success bool `json:"success"`
	}{true})
}

func (a *Auth) updateUser(w http.ResponseWriter, r *http.Request) {
	user, ok := a.activeUser(w, r)
	if !ok {
		return
	}
	body, ok := a.readObject(w, r)
	if !ok {
		return
	}
	if !strict(body, "name", "lastName", "phone") {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid profile input")
		return
	}
	first, firstSet, firstOK := optionalName(body, "name")
	last, lastSet, lastOK := optionalName(body, "lastName")
	phone, phoneSet, phoneOK := optionalPhone(body, false)
	if !firstOK || !lastOK || !phoneOK || !firstSet && !lastSet && !phoneSet {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid profile input")
		return
	}
	if !firstSet {
		first = user.FirstName
	}
	if !lastSet {
		last = user.LastName
	}
	if !phoneSet {
		phone = user.Phone
	}
	now := clock.Now()
	err := a.q().UpdateUserProfile(r.Context(), dbq.UpdateUserProfileParams{
		FirstName: first, LastName: last, Phone: phone, Email: user.Email, Now: now, ID: user.ID,
	})
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Status bool `json:"status"`
	}{true})
}

func (a *Auth) changeEmail(w http.ResponseWriter, r *http.Request) {
	user, ok := a.activeUser(w, r)
	if !ok {
		return
	}
	body, ok := a.readObject(w, r)
	if !ok {
		return
	}
	email, isStr := strField(body, "newEmail")
	if !isStr || !validEmail(email) {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "[body.newEmail] Invalid email address")
		return
	}
	email = lowerEmail(email)
	if email == user.Email {
		writeMsg(w, http.StatusBadRequest, apperr.CodeBadRequest, "Email is the same")
		return
	}
	other, err := a.q().GetUserByEmail(r.Context(), email)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		a.writeErr(w, r, err)
		return
	}
	if err == nil && other.ID != user.ID {
		writeJSON(w, http.StatusOK, struct {
			Status bool `json:"status"`
		}{true})
		return
	}
	now := clock.Now()
	err = a.q().UpdateUserProfile(r.Context(), dbq.UpdateUserProfileParams{
		FirstName: user.FirstName, LastName: user.LastName, Phone: user.Phone, Email: email, Now: now, ID: user.ID,
	})
	if err != nil {
		if emailTaken(err) {
			writeJSON(w, http.StatusOK, struct {
				Status bool `json:"status"`
			}{true})
			return
		}
		a.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Status bool `json:"status"`
	}{true})
}

func (a *Auth) changePassword(w http.ResponseWriter, r *http.Request) {
	user, ok := a.activeUser(w, r)
	if !ok {
		return
	}
	body, ok := a.readObject(w, r)
	if !ok {
		return
	}
	if !strict(body, "currentPassword", "newPassword", "revokeOtherSessions") {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid password input")
		return
	}
	current, currentOK := strField(body, "currentPassword")
	next, nextOK := strField(body, "newPassword")
	if _, present := body["revokeOtherSessions"]; present {
		if _, isBool := body["revokeOtherSessions"].(bool); !isBool {
			writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid password input")
			return
		}
	}
	if !currentOK || current == "" || !nextOK || !passwordLenOK(next) {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid password input")
		return
	}
	match, err := Verify(r.Context(), current, user.PasswordHash)
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	if !match {
		writeMsg(w, http.StatusBadRequest, apperr.CodeInvalidPassword, "Invalid password")
		return
	}
	hashed, err := Hash(r.Context(), next)
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	err = db.InTx(r.Context(), a.pool, func(q *dbq.Queries, _ pgx.Tx) error {
		now := clock.Now()
		if err := q.UpdateUserPassword(r.Context(), dbq.UpdateUserPasswordParams{
			PasswordHash: hashed, Now: now, ID: user.ID,
		}); err != nil {
			return err
		}
		if err := q.DeleteUserAuthSessions(r.Context(), user.ID); err != nil {
			return err
		}
		if err := q.DeleteUserAPIKeys(r.Context(), user.ID); err != nil {
			return err
		}
		return revokeOAuth(r.Context(), q, user.ID)
	})
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	if err := a.issueSession(r.Context(), w, r, user.ID); err != nil {
		a.writeErr(w, r, err)
		return
	}
	fresh, err := a.q().GetUserByID(r.Context(), user.ID)
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		User userJSON `json:"user"`
	}{userView(fresh)})
}

// activeUser is a non-banned cookie user. It writes 401 and returns false otherwise.
func (a *Auth) activeUser(w http.ResponseWriter, r *http.Request) (dbq.User, bool) {
	user, ok, err := a.cookieUser(r)
	if err != nil {
		a.writeErr(w, r, err)
		return dbq.User{}, false
	}
	if !ok || user.Banned {
		writeMsg(w, http.StatusUnauthorized, apperr.CodeUnauthorized, "Unauthorized")
		return dbq.User{}, false
	}
	return user, true
}

func optionalPhone(obj map[string]any, nullable bool) (value *string, present, valid bool) {
	raw, present := obj["phone"]
	if !present {
		return nil, false, true
	}
	if raw == nil {
		if !nullable {
			return nil, true, false
		}
		return nil, true, true
	}
	s, ok := raw.(string)
	if !ok || !phoneRE.MatchString(s) {
		return nil, true, false
	}
	return &s, true, true
}
