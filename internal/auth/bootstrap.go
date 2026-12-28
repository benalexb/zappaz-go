package auth

import (
	"context"
	"errors"
	"log/slog"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	msgAdminConfig = "Set a valid ADMIN_EMAIL and ADMIN_PASSWORD (8–128 characters) for initial setup or password reset."
	msgAdminReset  = "ADMIN_EMAIL must identify an existing administrator to reset the password."
	msgAdminFailed = "Administrator creation failed. Check ADMIN_EMAIL, ADMIN_PASSWORD, database connectivity and whether the email already exists."
)

// Bootstrap creates the first administrator or resets the named one's password.
// It holds zappaz:admin-setup for the check and the write.
func Bootstrap(ctx context.Context, pool *pgxpool.Pool, cfg *config.Config) error {
	var outcome string
	err := db.InTx(ctx, pool, func(q *dbq.Queries, tx pgx.Tx) error {
		if err := db.LockXact(ctx, tx, db.AdminSetupLockKey()); err != nil {
			return err
		}
		n, err := q.CountUsersFiltered(ctx, nil)
		if err != nil {
			return err
		}
		if n > 0 && !cfg.AdminResetPassword {
			return nil
		}
		if !adminCredsOK(cfg) {
			return errors.New(msgAdminConfig) //nolint:staticcheck // ST1005: operator-facing sentence, period included.
		}
		hashed, err := Hash(ctx, cfg.AdminPassword)
		if err != nil {
			return err
		}
		now := clock.Now()
		if n == 0 {
			id, err := newID()
			if err != nil {
				return err
			}
			if err := q.InsertAuthUser(ctx, dbq.InsertAuthUserParams{
				ID: id, Email: lowerEmail(cfg.AdminEmail), FirstName: "Admin", LastName: "Zappaz",
				PasswordHash: hashed, Role: "ADMIN", Now: now,
			}); err != nil {
				return err
			}
			outcome = "created"
			return nil
		}
		user, err := q.GetUserByEmail(ctx, lowerEmail(cfg.AdminEmail))
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && user.Role != "ADMIN") {
			return errors.New(msgAdminReset) //nolint:staticcheck // ST1005: operator-facing sentence, period included.
		}
		if err != nil {
			return err
		}
		if err := q.UpdateUserPassword(ctx, dbq.UpdateUserPasswordParams{
			PasswordHash: hashed, Now: now, ID: user.ID,
		}); err != nil {
			return err
		}
		if err := q.DeleteUserAuthSessions(ctx, user.ID); err != nil {
			return err
		}
		if err := q.DeleteUserAPIKeys(ctx, user.ID); err != nil {
			return err
		}
		if err := revokeOAuth(ctx, q, user.ID); err != nil {
			return err
		}
		outcome = "reset"
		return nil
	})
	if err != nil {
		slog.Error(safeAdminError(err), "err", err)
		return err
	}
	switch outcome {
	case "created":
		slog.Info("Initial administrator created")
	case "reset":
		slog.Warn("Administrator password reset. Remove ADMIN_RESET_PASSWORD before the next restart.")
	}
	return nil
}

// CreateAdmin inserts one administrator. The CLI prints msgAdminFailed on any error.
func CreateAdmin(ctx context.Context, pool *pgxpool.Pool, cfg *config.Config) error {
	if !adminCredsOK(cfg) {
		return errors.New(msgAdminFailed) //nolint:staticcheck // ST1005: the CLI prints this sentence, period included.
	}
	hashed, err := Hash(ctx, cfg.AdminPassword)
	if err != nil {
		return err
	}
	id, err := newID()
	if err != nil {
		return err
	}
	err = dbq.New(pool).InsertAuthUser(ctx, dbq.InsertAuthUserParams{
		ID: id, Email: lowerEmail(cfg.AdminEmail), FirstName: "Admin", LastName: "Zappaz",
		PasswordHash: hashed, Role: "ADMIN", Now: clock.Now(),
	})
	if err != nil {
		return err
	}
	return nil
}

// AdminFailure is the CLI sentence. It contains no values.
func AdminFailure() string { return msgAdminFailed }

func adminCredsOK(cfg *config.Config) bool {
	return cfg != nil && validEmail(cfg.AdminEmail) && passwordLenOK(cfg.AdminPassword)
}

func safeAdminError(err error) string {
	if err.Error() == msgAdminConfig || err.Error() == msgAdminReset {
		return err.Error()
	}
	return "administrator bootstrap failed"
}
