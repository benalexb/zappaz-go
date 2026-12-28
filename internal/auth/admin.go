package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const lastAdminMessage = "The last administrator cannot be removed."

func (a *Auth) listUsers(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.adminUser(w, r); !ok {
		return
	}
	q := r.URL.Query()
	var role *string
	if q.Get("filterField") == "role" && q.Get("filterOperator") == "eq" && q.Get("filterValue") != "" {
		value := q.Get("filterValue")
		role = &value
	}
	limit, limitOK := queryInt(q.Get("limit"))
	offset, offsetOK := queryInt(q.Get("offset"))
	lim := int32(1000000)
	off := int32(0)
	if limitOK && limit > 0 {
		lim = limit
	}
	if offsetOK && offset > 0 {
		off = offset
	}
	rows, err := a.q().ListUsers(r.Context(), dbq.ListUsersParams{Role: role, Off: off, Lim: lim})
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	total, err := a.q().CountUsersFiltered(r.Context(), role)
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	users := make([]userJSON, len(rows))
	for i, row := range rows {
		users[i] = userViewList(row)
	}
	body := listUsersBody{Users: users, Total: total}
	if limitOK && limit > 0 {
		body.Limit = &limit
	}
	if offsetOK && offset > 0 {
		body.Offset = &offset
	}
	writeJSON(w, http.StatusOK, body)
}

type listUsersBody struct {
	Users  []userJSON `json:"users"`
	Total  int64      `json:"total"`
	Limit  *int32     `json:"limit,omitempty"`
	Offset *int32     `json:"offset,omitempty"`
}

func (a *Auth) createUser(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.adminUser(w, r); !ok {
		return
	}
	body, ok := a.readObject(w, r)
	if !ok {
		return
	}
	in, ok := parseCreateUser(body)
	if !ok {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid user input")
		return
	}
	if a.emailExists(w, r, in.email, "") {
		return
	}
	hashed, err := Hash(r.Context(), in.password)
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	id, err := newID()
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	now := clock.Now()
	err = a.q().InsertAuthUser(r.Context(), dbq.InsertAuthUserParams{
		ID: id, Email: in.email, FirstName: in.first, LastName: in.last, Phone: in.phone,
		PasswordHash: hashed, Role: in.role, Now: now,
	})
	if emailTaken(err) {
		writeMsg(w, http.StatusBadRequest, apperr.CodeUserAlreadyExists, "User already exists. Use another email.")
		return
	}
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	row, err := a.q().GetUserByID(r.Context(), id)
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		User userJSON `json:"user"`
	}{userView(row)})
}

func (a *Auth) adminUpdateUser(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.adminUser(w, r); !ok {
		return
	}
	body, ok := a.readObject(w, r)
	if !ok {
		return
	}
	userID, data, ok := parseAdminUpdate(body)
	if !ok {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid user input")
		return
	}
	user, err := a.q().GetUserByID(r.Context(), userID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeMsg(w, http.StatusNotFound, apperr.CodeUserNotFound, "User not found")
		return
	}
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	if data.emailSet && data.email != user.Email && a.emailExists(w, r, data.email, user.ID) {
		return
	}
	if data.firstSet {
		user.FirstName = data.first
	}
	if data.lastSet {
		user.LastName = data.last
	}
	if data.phoneSet {
		user.Phone = data.phone
	}
	if data.emailSet {
		user.Email = data.email
	}
	now := clock.Now()
	err = a.q().UpdateUserProfile(r.Context(), dbq.UpdateUserProfileParams{
		FirstName: user.FirstName, LastName: user.LastName, Phone: user.Phone,
		Email: user.Email, Now: now, ID: user.ID,
	})
	if emailTaken(err) {
		writeMsg(w, http.StatusBadRequest, apperr.CodeUserAlreadyExists, "User already exists. Use another email.")
		return
	}
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	user.UpdatedAt = now
	writeJSON(w, http.StatusOK, userView(user))
}

func (a *Auth) setRole(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.adminUser(w, r); !ok {
		return
	}
	body, ok := a.readObject(w, r)
	if !ok {
		return
	}
	if !strict(body, "userId", "role") {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid user input")
		return
	}
	userID, idOK := strField(body, "userId")
	role, roleOK := strField(body, "role")
	if !idOK || userID == "" || !roleOK || (role != "USER" && role != "ADMIN") {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid user input")
		return
	}
	var updated dbq.User
	err := db.InTx(r.Context(), a.pool, func(q *dbq.Queries, tx pgx.Tx) error {
		if err := db.LockXact(r.Context(), tx, db.LastAdminLockKey()); err != nil {
			return err
		}
		user, err := q.GetUserByID(r.Context(), userID)
		if err != nil {
			return err
		}
		if user.Role == "ADMIN" && !user.Banned && role != "ADMIN" {
			n, err := q.CountActiveAdmins(r.Context())
			if err != nil {
				return err
			}
			if n <= 1 {
				return errLastAdmin
			}
		}
		now := clock.Now()
		if err := q.UpdateUserRole(r.Context(), dbq.UpdateUserRoleParams{Role: role, Now: now, ID: user.ID}); err != nil {
			return err
		}
		user.Role = role
		user.UpdatedAt = now
		updated = user
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		writeMsg(w, http.StatusNotFound, apperr.CodeUserNotFound, "User not found")
		return
	}
	if errors.Is(err, errLastAdmin) || lastAdminDB(err) {
		writeMsg(w, http.StatusConflict, apperr.CodeLastAdmin, lastAdminMessage)
		return
	}
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		User userJSON `json:"user"`
	}{userView(updated)})
}

func (a *Auth) setUserPassword(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.adminUser(w, r); !ok {
		return
	}
	body, ok := a.readObject(w, r)
	if !ok {
		return
	}
	if !strict(body, "userId", "newPassword") {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid password input")
		return
	}
	userID, idOK := strField(body, "userId")
	password, pwOK := strField(body, "newPassword")
	if !idOK || userID == "" || !pwOK || !passwordLenOK(password) {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid password input")
		return
	}
	if _, err := a.q().GetUserByID(r.Context(), userID); errors.Is(err, pgx.ErrNoRows) {
		writeMsg(w, http.StatusNotFound, apperr.CodeUserNotFound, "User not found")
		return
	} else if err != nil {
		a.writeErr(w, r, err)
		return
	}
	hashed, err := Hash(r.Context(), password)
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	err = db.InTx(r.Context(), a.pool, func(q *dbq.Queries, _ pgx.Tx) error {
		now := clock.Now()
		if err := q.UpdateUserPassword(r.Context(), dbq.UpdateUserPasswordParams{
			PasswordHash: hashed, Now: now, ID: userID,
		}); err != nil {
			return err
		}
		if err := q.DeleteUserAuthSessions(r.Context(), userID); err != nil {
			return err
		}
		if err := q.DeleteUserAPIKeys(r.Context(), userID); err != nil {
			return err
		}
		return revokeOAuth(r.Context(), q, userID)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		writeMsg(w, http.StatusNotFound, apperr.CodeUserNotFound, "User not found")
		return
	}
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Status bool `json:"status"`
	}{true})
}

func (a *Auth) removeUser(w http.ResponseWriter, r *http.Request) {
	actor, ok := a.adminUser(w, r)
	if !ok {
		return
	}
	body, ok := a.readObject(w, r)
	if !ok {
		return
	}
	if !strict(body, "userId") {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid user input")
		return
	}
	userID, idOK := strField(body, "userId")
	if !idOK || userID == "" {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid user input")
		return
	}
	sessionIDs, err := a.blockUser(r.Context(), actor.ID, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeMsg(w, http.StatusNotFound, apperr.CodeUserNotFound, "User not found")
		return
	}
	if errors.Is(err, errLastAdmin) || lastAdminDB(err) {
		writeMsg(w, http.StatusConflict, apperr.CodeLastAdmin, lastAdminMessage)
		return
	}
	if errors.Is(err, errSelfDelete) {
		writeMsg(w, http.StatusBadRequest, apperr.CodeSelfDelete, "You cannot delete your own account.")
		return
	}
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	if err := a.deleteBlockedUser(r.Context(), userID, sessionIDs); err != nil {
		a.writeErr(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Success bool `json:"success"`
	}{true})
}

// blockUser ends the user's access and returns the WhatsApp sessions left to remove.
// It commits before the removal starts, so a failure there leaves the account blocked.
func (a *Auth) blockUser(ctx context.Context, actorID, userID string) ([]string, error) {
	var sessionIDs []string
	err := db.InTx(ctx, a.pool, func(q *dbq.Queries, tx pgx.Tx) error {
		if err := db.LockXact(ctx, tx, db.LastAdminLockKey()); err != nil {
			return err
		}
		user, err := q.GetUserByID(ctx, userID)
		if err != nil {
			return err
		}
		if user.Role == "ADMIN" && !user.Banned {
			n, err := q.CountActiveAdmins(ctx)
			if err != nil {
				return err
			}
			if n <= 1 {
				return errLastAdmin
			}
		}
		if user.ID == actorID {
			return errSelfDelete
		}
		// Session creation checks the block under this lock, so the list below is complete.
		if err := db.LockXact(ctx, tx, db.SessionQuotaLockKey(user.ID)); err != nil {
			return err
		}
		if err := q.BanUser(ctx, dbq.BanUserParams{ID: user.ID, Now: clock.Now()}); err != nil {
			return err
		}
		if err := q.DeleteUserAuthSessions(ctx, user.ID); err != nil {
			return err
		}
		if err := revokeOAuth(ctx, q, user.ID); err != nil {
			return err
		}
		sessionIDs, err = q.ListUserWASessionIDs(ctx, &user.ID)
		return err
	})
	return sessionIDs, err
}

// deleteBlockedUser removes the sessions and then the user. Every step can be repeated.
func (a *Auth) deleteBlockedUser(ctx context.Context, userID string, sessionIDs []string) error {
	for _, id := range sessionIDs {
		if a.remover == nil {
			if err := a.q().DeleteWASession(ctx, id); err != nil {
				return fmt.Errorf("delete session %s of blocked user %s: %w", id, userID, err)
			}
			continue
		}
		err := a.remover.Remove(ctx, id)
		var app *apperr.Error
		if errors.As(err, &app) && app.Code == apperr.CodeSessionNotFound {
			continue
		}
		if err != nil {
			return fmt.Errorf("remove session %s of blocked user %s: %w", id, userID, err)
		}
	}
	if err := a.q().DeleteUser(ctx, userID); err != nil {
		return fmt.Errorf("delete blocked user %s: %w", userID, err)
	}
	return nil
}

func (a *Auth) adminUser(w http.ResponseWriter, r *http.Request) (dbq.User, bool) {
	user, ok, err := a.cookieUser(r)
	if err != nil {
		a.writeErr(w, r, err)
		return dbq.User{}, false
	}
	if !ok {
		writeMsg(w, http.StatusUnauthorized, apperr.CodeUnauthorized, "Unauthorized")
		return dbq.User{}, false
	}
	if user.Banned || user.Role != "ADMIN" {
		writeMsg(w, http.StatusForbidden, apperr.CodeForbidden, "Forbidden")
		return dbq.User{}, false
	}
	return user, true
}

func (a *Auth) emailExists(w http.ResponseWriter, r *http.Request, email, exceptID string) bool {
	other, err := a.q().GetUserByEmail(r.Context(), email)
	if errors.Is(err, pgx.ErrNoRows) {
		return false
	}
	if err != nil {
		a.writeErr(w, r, err)
		return true
	}
	if other.ID == exceptID {
		return false
	}
	writeMsg(w, http.StatusBadRequest, apperr.CodeUserAlreadyExists, "User already exists. Use another email.")
	return true
}

type createInput struct {
	email, password, first, last, role string
	phone                              *string
}

func parseCreateUser(body map[string]any) (createInput, bool) {
	if !strict(body, "email", "password", "name", "role", "data") {
		return createInput{}, false
	}
	email, emailOK := strField(body, "email")
	password, pwOK := strField(body, "password")
	first, firstSet, firstOK := optionalName(body, "name")
	if !emailOK || !validEmail(email) || !pwOK || !passwordLenOK(password) || !firstSet || !firstOK {
		return createInput{}, false
	}
	role := "USER"
	if raw, present := body["role"]; present {
		s, ok := raw.(string)
		if !ok || (s != "USER" && s != "ADMIN") {
			return createInput{}, false
		}
		role = s
	}
	data, ok := body["data"].(map[string]any)
	if !ok || !strict(data, "lastName", "phone") {
		return createInput{}, false
	}
	last, lastSet, lastOK := optionalName(data, "lastName")
	phone, _, phoneOK := optionalPhone(data, true)
	if !lastSet || !lastOK || !phoneOK {
		return createInput{}, false
	}
	return createInput{email: lowerEmail(email), password: password, first: first, last: last, role: role, phone: phone}, true
}

type updateData struct {
	first, last, email string
	phone              *string
	firstSet, lastSet  bool
	emailSet, phoneSet bool
}

func parseAdminUpdate(body map[string]any) (string, updateData, bool) {
	if !strict(body, "userId", "data") {
		return "", updateData{}, false
	}
	userID, idOK := strField(body, "userId")
	data, ok := body["data"].(map[string]any)
	if !idOK || userID == "" || !ok || !strict(data, "name", "lastName", "email", "phone") || len(data) == 0 {
		return "", updateData{}, false
	}
	var out updateData
	var valid bool
	out.first, out.firstSet, valid = optionalName(data, "name")
	if !valid {
		return "", updateData{}, false
	}
	out.last, out.lastSet, valid = optionalName(data, "lastName")
	if !valid {
		return "", updateData{}, false
	}
	if raw, present := data["email"]; present {
		s, ok := raw.(string)
		if !ok || !validEmail(s) {
			return "", updateData{}, false
		}
		out.email = lowerEmail(s)
		out.emailSet = true
	}
	var phoneOK bool
	out.phone, out.phoneSet, phoneOK = optionalPhone(data, true)
	if !phoneOK {
		return "", updateData{}, false
	}
	return userID, out, true
}

func queryInt(s string) (int32, bool) {
	if s == "" {
		return 0, false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 32)
	if err != nil {
		return 0, false
	}
	return int32(n), true
}

var (
	errLastAdmin  = errors.New("last administrator")
	errSelfDelete = errors.New("own account")
)

func emailTaken(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func lastAdminDB(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23514" && pgErr.ConstraintName == "users_last_admin"
}
