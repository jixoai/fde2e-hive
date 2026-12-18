package httpapi

import (
	"context"
	"time"
)

const (
	serviceCleanupInterval     = time.Minute
	serviceCleanupBatchSize    = 100
	serviceCleanupMaxBatches   = 10
	serviceJobResultRetention  = 7 * 24 * time.Hour
	serviceCleanupQueryTimeout = 30 * time.Second
)

func (s *serviceAPI) cleanupExpiredJobsBatch(ctx context.Context) (int64, error) {
	tag, err := s.pool.Exec(ctx, `WITH expired AS (
		SELECT id FROM service_jobs
		WHERE finished_at IS NOT NULL AND expires_at<=now()-($1 * interval '1 second')
		ORDER BY expires_at,id LIMIT $2 FOR UPDATE SKIP LOCKED
	)
	DELETE FROM service_jobs j USING expired WHERE j.id=expired.id`, serviceJobResultRetention.Seconds(), serviceCleanupBatchSize)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func (s *serviceAPI) runMaintenance(ctx context.Context) {
	ticker := time.NewTicker(serviceCleanupInterval)
	defer ticker.Stop()
	s.runMaintenanceSweep(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.runMaintenanceSweep(ctx)
		}
	}
}

func (s *serviceAPI) runMaintenanceSweep(ctx context.Context) {
	maintenanceCtx, cancel := context.WithTimeout(ctx, serviceCleanupQueryTimeout)
	defer cancel()

	var expiredJobs int64
	for range serviceCleanupMaxBatches {
		count, err := s.expireJobsBatch(maintenanceCtx)
		if err != nil {
			s.api.logger.Warn("private service: expire jobs", "error", err)
			return
		}
		expiredJobs += count
		if count == 0 {
			break
		}
	}

	var deletedJobs int64
	for range serviceCleanupMaxBatches {
		count, err := s.cleanupExpiredJobsBatch(maintenanceCtx)
		if err != nil {
			s.api.logger.Warn("private service: delete expired jobs", "error", err)
			return
		}
		deletedJobs += count
		if count == 0 {
			break
		}
	}
	if expiredJobs > 0 || deletedJobs > 0 {
		s.api.logger.Info("private service: lifecycle cleanup complete", "expired_jobs", expiredJobs, "deleted_jobs", deletedJobs)
	}
	if expiredJobs > 0 {
		s.notifyCallbackDispatch()
	}
}
