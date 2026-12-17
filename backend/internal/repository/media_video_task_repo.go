package repository

import (
	"context"
	"encoding/json"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

func (r *accountRepository) CreateMediaVideoTask(ctx context.Context, task *service.MediaVideoTask) error {
	body, err := json.Marshal(task)
	if err != nil {
		return err
	}
	_, err = r.sql.ExecContext(ctx, `INSERT INTO media_video_tasks(task_id,user_id,api_key_id,account_id,idempotency_key,payload_hash,status,data) VALUES($1,$2,$3,$4,NULLIF($5,''),$6,$7,$8::jsonb)`, task.ID, task.UserID, task.APIKeyID, task.AccountID, task.IdempotencyKey, task.PayloadHash, task.Status, string(body))
	return err
}

func (r *accountRepository) GetMediaVideoTask(ctx context.Context, id string, userID, keyID int64) (*service.MediaVideoTask, error) {
	return r.readMediaVideoTask(ctx, `SELECT data FROM media_video_tasks WHERE task_id=$1 AND user_id=$2 AND api_key_id=$3`, id, userID, keyID)
}

func (r *accountRepository) GetMediaVideoTaskByKey(ctx context.Context, key string, userID, keyID int64) (*service.MediaVideoTask, error) {
	if key == "" {
		return nil, service.ErrMediaVideoTaskNotFound
	}
	return r.readMediaVideoTask(ctx, `SELECT data FROM media_video_tasks WHERE idempotency_key=$1 AND user_id=$2 AND api_key_id=$3`, key, userID, keyID)
}

func (r *accountRepository) readMediaVideoTask(ctx context.Context, query, arg string, userID, keyID int64) (*service.MediaVideoTask, error) {
	rows, err := r.sql.QueryContext(ctx, query, arg, userID, keyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, service.ErrMediaVideoTaskNotFound
	}
	var data []byte
	if err := rows.Scan(&data); err != nil {
		return nil, err
	}
	var task service.MediaVideoTask
	if err := json.Unmarshal(data, &task); err != nil {
		return nil, err
	}
	return &task, nil
}

func (r *accountRepository) UpdateMediaVideoTask(ctx context.Context, task *service.MediaVideoTask, delay time.Duration) error {
	body, err := json.Marshal(task)
	if err != nil {
		return err
	}
	_, err = r.sql.ExecContext(ctx, `UPDATE media_video_tasks SET status=$2,data=$3::jsonb,next_poll_at=NOW()+($4 * INTERVAL '1 second'),lease_until=NULL,updated_at=NOW() WHERE task_id=$1`, task.ID, task.Status, string(body), delay.Seconds())
	return err
}

func (r *accountRepository) ClaimMediaVideoTasks(ctx context.Context, limit int, lease time.Duration) ([]*service.MediaVideoTask, error) {
	rows, err := r.sql.QueryContext(ctx, `WITH due AS (SELECT task_id FROM media_video_tasks WHERE (status IN ('queued','in_progress','settling') OR (status='submitting' AND updated_at < NOW()-INTERVAL '3 minutes')) AND next_poll_at<=NOW() AND (lease_until IS NULL OR lease_until<NOW()) ORDER BY next_poll_at LIMIT $1 FOR UPDATE SKIP LOCKED) UPDATE media_video_tasks t SET lease_until=NOW()+($2 * INTERVAL '1 second') FROM due WHERE t.task_id=due.task_id RETURNING t.data`, limit, lease.Seconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var tasks []*service.MediaVideoTask
	for rows.Next() {
		var data []byte
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var task service.MediaVideoTask
		if err := json.Unmarshal(data, &task); err != nil {
			return nil, err
		}
		tasks = append(tasks, &task)
	}
	return tasks, rows.Err()
}
