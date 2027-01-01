// Package audit writes every audited action to Postgres (long-term store).
package audit

import (
	"context"
	"log"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/kodemillhq/simple-k8s/internal/models"
)

type Logger struct{ pool *pgxpool.Pool }

func New(pool *pgxpool.Pool) *Logger { return &Logger{pool: pool} }

type Entry struct {
	UserID      *uuid.UUID
	UserEmail   string
	ClusterID   *uuid.UUID
	ClusterName string
	Actor       string // "user" | "gitops:<app>" | "token:<name>" | "system"
	Action      string
	Resource    string
	Namespace   string
	Name        string // object name, when the action targets one object
	Allowed     bool
	Reason      string
	DryRun      bool
}

// Log never fails the request, but it never swallows errors either.
func (l *Logger) Log(ctx context.Context, e Entry) {
	if l == nil || l.pool == nil {
		return
	}
	_, err := l.pool.Exec(context.WithoutCancel(ctx), `
		INSERT INTO audit_logs (user_id, user_email, cluster_id, cluster_name, actor, action, resource, namespace, object_name, dry_run, allowed, deny_reason)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`,
		e.UserID, e.UserEmail, e.ClusterID, e.ClusterName, e.Actor, e.Action, e.Resource, e.Namespace, e.Name, e.DryRun, e.Allowed, e.Reason)
	if err != nil {
		log.Printf("AUDIT WRITE FAILED (%s %s by %s): %v", e.Action, e.Resource, e.Actor, err)
	}
}

func (l *Logger) List(ctx context.Context, limit int) ([]models.AuditLog, error) {
	rows, err := l.pool.Query(ctx, `
		SELECT id, user_id, user_email, cluster_id, cluster_name, actor, action, resource, namespace, object_name, dry_run, allowed, deny_reason, created_at
		FROM audit_logs ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.AuditLog{}
	for rows.Next() {
		var a models.AuditLog
		if err := rows.Scan(&a.ID, &a.UserID, &a.UserEmail, &a.ClusterID, &a.ClusterName, &a.Actor, &a.Action, &a.Resource,
			&a.Namespace, &a.Name, &a.DryRun, &a.Allowed, &a.DenyReason, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
