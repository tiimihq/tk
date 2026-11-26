package app

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"time"

	"github.com/tiimihq/tk/internal/backup"
	"github.com/tiimihq/tk/internal/domain"
)

// SetBuild records the build version stamped into backup manifests.
func (s *Service) SetBuild(version string) { s.build = version }

func (s *Service) needData() error {
	if s.dataDir == "" {
		return domain.Fail("capability_unavailable", "This service has no data directory configured for backups", "")
	}
	return nil
}

// CreateBackup takes a verified, consistent backup on a person's request. It is taken through
// a separate read-only connection, so it does not block the service while it runs.
func (s *Service) CreateBackup(ctx context.Context, c domain.Context) (backup.Entry, error) {
	if err := requireHuman(c); err != nil {
		return backup.Entry{}, err
	}
	if err := s.needData(); err != nil {
		return backup.Entry{}, err
	}
	if err := s.authorizeOnly(ctx, c); err != nil {
		return backup.Entry{}, err
	}
	return backup.Create(ctx, s.dataDir, backup.KindManual, s.build)
}

func (s *Service) authorizeOnly(ctx context.Context, c domain.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	return authorize(ctx, tx, c)
}

func (s *Service) ListBackups(ctx context.Context, c domain.Context) ([]backup.Entry, error) {
	if err := s.needData(); err != nil {
		return nil, err
	}
	if err := s.authorizeOnly(ctx, c); err != nil {
		return nil, err
	}
	return backup.List(s.dataDir)
}

// VerifyBackup runs the full inspection on one backup.
func (s *Service) VerifyBackup(ctx context.Context, c domain.Context, id string) (backup.Entry, error) {
	if err := s.needData(); err != nil {
		return backup.Entry{}, err
	}
	if err := s.authorizeOnly(ctx, c); err != nil {
		return backup.Entry{}, err
	}
	path, err := backup.Resolve(s.dataDir, id)
	if err != nil {
		return backup.Entry{}, domain.Fail("not_found", err.Error(), "id")
	}
	return backup.Verify(path)
}

const (
	// AutoBackupEvery is how often a scheduled backup is due; AutoBackupKeep how many are kept.
	AutoBackupEvery = 24 * time.Hour
	AutoBackupKeep  = 7
)

// AutoBackup takes a scheduled backup when one is due and something changed since the last
// one, then prunes old scheduled backups. Manual, pre-upgrade and pre-restore backups are
// never pruned. It returns nil when nothing was due.
func (s *Service) AutoBackup(ctx context.Context) (*backup.Entry, error) {
	if s.dataDir == "" {
		return nil, nil
	}
	newest, err := backup.NewestOfKind(s.dataDir, backup.KindAuto)
	if err != nil {
		return nil, err
	}
	var history int
	if err = s.db.QueryRowContext(ctx, "SELECT count(*) FROM history").Scan(&history); err != nil {
		return nil, err
	}
	if history == 0 {
		return nil, nil // nothing to protect yet: do not litter a fresh install with empty backups
	}
	if newest != nil {
		if t, perr := time.Parse(time.RFC3339Nano, newest.CreatedAt); perr == nil && time.Since(t) < AutoBackupEvery {
			return nil, nil
		}
		if newest.Counts["history"] == history {
			return nil, nil // nothing has changed since the last scheduled backup
		}
	}
	e, err := backup.Create(ctx, s.dataDir, backup.KindAuto, s.build)
	if err != nil {
		return nil, err
	}
	if _, err = backup.Prune(s.dataDir, backup.KindAuto, AutoBackupKeep); err != nil {
		return &e, err
	}
	return &e, nil
}

// FinalizeRestore prepares a freshly restored database before it replaces the live one. A
// restore rewinds time, so two things must not survive it:
//   - the change-feed epoch: every cursor clients hold refers to history that no longer
//     exists, so the epoch is rotated and clients are told to reload (cursor_reset);
//   - active claims: their workers believe they hold work the restored data says was in a
//     different state, so the claims are ended and the issues returned to Ready or Triage.
//
// It runs in one transaction and is applied to the candidate, never to the live database.
func FinalizeRestore(ctx context.Context, db *sql.DB) error {
	s := New(db)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var buf [16]byte
	if _, err = rand.Read(buf[:]); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE meta SET value=? WHERE key='epoch'", hex.EncodeToString(buf[:])); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO meta(key,value) VALUES('restored_at',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", now()); err != nil {
		return err
	}
	// A backup holds credentials as they were when it was taken, so restoring would silently
	// un-revoke any credential revoked since. Every credential is revoked; agents need new ones.
	if _, err = tx.ExecContext(ctx, "UPDATE agent_credential SET revoked_ms=?,revoked_by=(SELECT id FROM actor WHERE kind='human' AND active=1 ORDER BY id LIMIT 1),revoke_reason='database restored from a backup' WHERE revoked_ms IS NULL", s.nowMS()); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT "+claimCols+" FROM claim WHERE state='active'")
	if err != nil {
		return err
	}
	var active []claimRow
	for rows.Next() {
		cl, err := scanClaim(rows)
		if err != nil {
			rows.Close()
			return err
		}
		active = append(active, cl)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return err
	}
	for _, cl := range active {
		sys, err := systemContext(ctx, tx, cl.workspaceID)
		if err != nil {
			return err
		}
		if err = s.endClaim(ctx, tx, cl, domain.ClaimSuperseded, "database restored from a backup"); err != nil {
			return err
		}
		i, err := s.reopen(ctx, tx, cl.issueID)
		if err != nil {
			return err
		}
		if err = recordHistory(ctx, tx, sys, i, s.nowMS()); err != nil {
			return err
		}
	}
	return tx.Commit()
}
