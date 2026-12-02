package auth

import (
	"bytes"
	"encoding/json"
	"net/http"
	"time"

	"github.com/benalexb/zappaz-go/internal/db/dbq"
)

type userJSON struct {
	Name          string  `json:"name"`
	Email         string  `json:"email"`
	EmailVerified bool    `json:"emailVerified"`
	Image         *string `json:"image"`
	CreatedAt     string  `json:"createdAt"`
	UpdatedAt     string  `json:"updatedAt"`
	Role          string  `json:"role"`
	Banned        bool    `json:"banned"`
	BanReason     *string `json:"banReason"`
	BanExpires    *string `json:"banExpires"`
	LastName      string  `json:"lastName"`
	Phone         *string `json:"phone"`
	ID            string  `json:"id"`
}

func userView(row dbq.User) userJSON {
	return userJSON{
		Name:      row.FirstName,
		Email:     row.Email,
		CreatedAt: iso(row.CreatedAt),
		UpdatedAt: iso(row.UpdatedAt),
		Role:      row.Role,
		Banned:    row.Banned,
		LastName:  row.LastName,
		Phone:     row.Phone,
		ID:        row.ID,
	}
}

func userViewList(row dbq.ListUsersRow) userJSON {
	return userJSON{
		Name:      row.FirstName,
		Email:     row.Email,
		CreatedAt: iso(row.CreatedAt),
		UpdatedAt: iso(row.UpdatedAt),
		Role:      row.Role,
		Banned:    row.Banned,
		LastName:  row.LastName,
		Phone:     row.Phone,
		ID:        row.ID,
	}
}

func iso(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

func isoPtr(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := iso(*t)
	return &s
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		http.Error(w, "Internal server error", http.StatusInternalServerError)
		return
	}
	body := bytes.TrimRight(buf.Bytes(), "\n")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func writeMsg(w http.ResponseWriter, status int, message, code string) {
	if code == "" {
		writeJSON(w, status, struct {
			Message string `json:"message"`
		}{message})
		return
	}
	writeJSON(w, status, struct {
		Message string `json:"message"`
		Code    string `json:"code"`
	}{message, code})
}

func writeEmpty(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
}
