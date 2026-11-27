// Package monitoring collects, stores and serves device metrics.
package monitoring

import (
	"context"
	"database/sql"
	"math"
	"time"

	"github.com/ashtik/ashtik-manager/internal/database"
)

// DeviceSample is one row of device metrics. Nil means "not available".
type DeviceSample struct {
	TS          int64
	CPULoad     *float64
	RAMUsed     *int64
	RAMTotal    *int64
	DiskUsed    *int64
	DiskTotal   *int64
	Temperature *float64
	Uptime      *int64
	PingRTT     *float64
	PingLoss    *float64
	RxBps       *float64
	TxBps       *float64
	RxPps       *float64
	TxPps       *float64
}

// InterfaceSample is one interface metric sample.
type InterfaceSample struct {
	Name     string
	TS       int64
	RxBps    *float64
	TxBps    *float64
	RxPps    *float64
	TxPps    *float64
	RxErrors *int64
	TxErrors *int64
	RxDrops  *int64
	TxDrops  *int64
}

// Point is a downsampled device metric point.
type Point struct {
	Offline     bool     `json:"offline,omitempty"`
	EmptyBucket bool     `json:"empty_bucket,omitempty"`
	TS          int64    `json:"ts"`
	CPULoad     *float64 `json:"cpu_load"`
	RAMUsed     *int64   `json:"ram_used"`
	RAMTotal    *int64   `json:"ram_total"`
	DiskUsed    *int64   `json:"disk_used"`
	DiskTotal   *int64   `json:"disk_total"`
	Temperature *float64 `json:"temperature"`
	Uptime      *int64   `json:"uptime"`
	PingRTT     *float64 `json:"ping_rtt"`
	PingLoss    *float64 `json:"ping_loss"`
	RxBps       *float64 `json:"rx_bps"`
	TxBps       *float64 `json:"tx_bps"`
	RxPps       *float64 `json:"rx_pps"`
	TxPps       *float64 `json:"tx_pps"`
}

// InterfacePoint is a downsampled interface metric point.
type InterfacePoint struct {
	TS       int64    `json:"ts"`
	RxBps    *float64 `json:"rx_bps"`
	TxBps    *float64 `json:"tx_bps"`
	RxPps    *float64 `json:"rx_pps"`
	TxPps    *float64 `json:"tx_pps"`
	RxErrors *int64   `json:"rx_errors"`
	TxErrors *int64   `json:"tx_errors"`
	RxDrops  *int64   `json:"rx_drops"`
	TxDrops  *int64   `json:"tx_drops"`
}

// Series is the response of a metric query.
type Series struct {
	From       int64                       `json:"from"`
	To         int64                       `json:"to"`
	Step       int64                       `json:"step"`
	Points     []Point                     `json:"points"`
	Interfaces map[string][]InterfacePoint `json:"interfaces,omitempty"`
}

// Store persists metrics in SQLite.
type Store struct {
	db *database.DB
}

// NewStore creates a metric store.
func NewStore(db *database.DB) *Store { return &Store{db: db} }

// InsertDevice writes one device sample.
func (s *Store) InsertDevice(ctx context.Context, deviceID string, m DeviceSample) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO device_metrics
		(device_id, ts, cpu_load, ram_used, ram_total, disk_used, disk_total, temperature,
		 uptime, ping_rtt, ping_loss, rx_bps, tx_bps, rx_pps, tx_pps)
		VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		deviceID, m.TS, m.CPULoad, m.RAMUsed, m.RAMTotal, m.DiskUsed, m.DiskTotal,
		m.Temperature, m.Uptime, m.PingRTT, m.PingLoss, m.RxBps, m.TxBps, m.RxPps, m.TxPps)
	return err
}

// InsertInterfaces writes interface samples in one transaction.
func (s *Store) InsertInterfaces(ctx context.Context, deviceID string, samples []InterfaceSample) error {
	if len(samples) == 0 {
		return nil
	}
	return s.db.Tx(ctx, func(tx *sql.Tx) error {
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO interface_metrics
			(device_id, name, ts, rx_bps, tx_bps, rx_pps, tx_pps, rx_errors, tx_errors, rx_drops, tx_drops)
			VALUES (?,?,?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for _, m := range samples {
			if _, err := stmt.ExecContext(ctx, deviceID, m.Name, m.TS, m.RxBps, m.TxBps,
				m.RxPps, m.TxPps, m.RxErrors, m.TxErrors, m.RxDrops, m.TxDrops); err != nil {
				return err
			}
		}
		return nil
	})
}

// ChooseStep picks a bucket size (seconds) that yields at most target points.
func ChooseStep(from, to time.Time, target int) int64 {
	if target <= 0 {
		target = 400
	}
	span := int64(to.Sub(from) / time.Second)
	if span <= 0 {
		return 30
	}
	steps := []int64{30, 60, 120, 300, 600, 900, 1800, 3600, 7200, 14400, 21600, 43200, 86400, 172800}
	for _, st := range steps {
		if span/st <= int64(target) {
			return st
		}
	}
	return steps[len(steps)-1]
}

// Query returns downsampled device metrics and optionally one interface series.
// Missing buckets are returned with nil values so the UI shows gaps.
func (s *Store) Query(ctx context.Context, deviceID string, from, to time.Time, step int64, iface string) (Series, error) {
	if step < 30 {
		step = 30
	}
	fromTS := from.Unix()
	toTS := to.Unix()
	first := (fromTS / step) * step
	series := Series{
		From: fromTS, To: toTS, Step: step,
		Points:     []Point{},
		Interfaces: map[string][]InterfacePoint{},
	}

	rows, err := s.db.QueryContext(ctx, `SELECT (ts / ?) * ? AS bucket,
		MAX(offline), AVG(cpu_load), AVG(ram_used), MAX(ram_total), AVG(disk_used), MAX(disk_total),
		AVG(temperature), MAX(uptime), AVG(ping_rtt), AVG(ping_loss),
		AVG(rx_bps), AVG(tx_bps), AVG(rx_pps), AVG(tx_pps)
		FROM device_metrics WHERE device_id = ? AND ts >= ? AND ts <= ?
		GROUP BY bucket ORDER BY bucket`, step, step, deviceID, first, toTS)
	if err != nil {
		return series, err
	}
	byBucket := map[int64]Point{}
	for rows.Next() {
		var bucket int64
		var cpu, diskUsed, temp, rtt, loss, rxBps, txBps, rxPps, txPps sql.NullFloat64
		var ramUsed, ramTotal, diskTotal, uptime sql.NullFloat64
		var offline bool
		if err := rows.Scan(&bucket, &offline, &cpu, &ramUsed, &ramTotal, &diskUsed, &diskTotal,
			&temp, &uptime, &rtt, &loss, &rxBps, &txBps, &rxPps, &txPps); err != nil {
			rows.Close()
			return series, err
		}
		byBucket[bucket] = Point{
			TS: bucket, Offline: offline,
			CPULoad:     fptr(cpu),
			RAMUsed:     fptrToIntPtr(ramUsed),
			RAMTotal:    fptrToIntPtr(ramTotal),
			DiskUsed:    fptrToIntPtr(diskUsed),
			DiskTotal:   fptrToIntPtr(diskTotal),
			Temperature: fptr(temp),
			Uptime:      fptrToIntPtr(uptime),
			PingRTT:     fptr(rtt),
			PingLoss:    fptr(loss),
			RxBps:       fptr(rxBps),
			TxBps:       fptr(txBps),
			RxPps:       fptr(rxPps),
			TxPps:       fptr(txPps),
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return series, err
	}
	rows.Close()

	for ts := first; ts <= toTS; ts += step {
		if p, ok := byBucket[ts]; ok {
			series.Points = append(series.Points, p)
		} else {
			series.Points = append(series.Points, Point{TS: ts, EmptyBucket: true})
		}
	}

	if iface != "" {
		ifPoints, err := s.queryInterface(ctx, deviceID, iface, first, toTS, step)
		if err != nil {
			return series, err
		}
		series.Interfaces[iface] = ifPoints
	}
	return series, nil
}

func (s *Store) queryInterface(ctx context.Context, deviceID, name string, first, to int64, step int64) ([]InterfacePoint, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT (ts / ?) * ? AS bucket,
		AVG(rx_bps), AVG(tx_bps), AVG(rx_pps), AVG(tx_pps),
		MAX(rx_errors), MAX(tx_errors), MAX(rx_drops), MAX(tx_drops)
		FROM interface_metrics WHERE device_id = ? AND name = ? AND ts >= ? AND ts <= ?
		GROUP BY bucket ORDER BY bucket`, step, step, deviceID, name, first, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byBucket := map[int64]InterfacePoint{}
	for rows.Next() {
		var bucket int64
		var rxBps, txBps, rxPps, txPps sql.NullFloat64
		var rxErr, txErr, rxDrop, txDrop sql.NullInt64
		if err := rows.Scan(&bucket, &rxBps, &txBps, &rxPps, &txPps, &rxErr, &txErr, &rxDrop, &txDrop); err != nil {
			return nil, err
		}
		byBucket[bucket] = InterfacePoint{
			TS: bucket, RxBps: fptr(rxBps), TxBps: fptr(txBps), RxPps: fptr(rxPps), TxPps: fptr(txPps),
			RxErrors: iptr(rxErr), TxErrors: iptr(txErr), RxDrops: iptr(rxDrop), TxDrops: iptr(txDrop),
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]InterfacePoint, 0, (to-first)/step+1)
	for ts := first; ts <= to; ts += step {
		if p, ok := byBucket[ts]; ok {
			out = append(out, p)
		} else {
			out = append(out, InterfacePoint{TS: ts})
		}
	}
	return out, nil
}

// ProcessedInterfaces returns interfaces that have stored metrics history.
func (s *Store) ProcessedInterfaces(ctx context.Context, deviceID string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT name FROM interface_metrics
		WHERE device_id = ? ORDER BY name`, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// Purge deletes metrics older than retentionDays.
func (s *Store) Purge(ctx context.Context, retentionDays int) error {
	if retentionDays <= 0 {
		return nil
	}
	cutoff := time.Now().AddDate(0, 0, -retentionDays).Unix()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM device_metrics WHERE ts < ?`, cutoff); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM interface_metrics WHERE ts < ?`, cutoff); err != nil {
		return err
	}
	return nil
}

// LatestTimestamps returns the newest metric timestamps per device (diagnostics).
func (s *Store) LatestTimestamps(ctx context.Context) (map[string]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT device_id, MAX(ts) FROM device_metrics GROUP BY device_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int64{}
	for rows.Next() {
		var id string
		var ts sql.NullInt64
		if err := rows.Scan(&id, &ts); err != nil {
			return nil, err
		}
		if ts.Valid {
			out[id] = ts.Int64
		}
	}
	return out, rows.Err()
}

func fptr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	f := v.Float64
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return nil
	}
	return &f
}

func fptrToIntPtr(v sql.NullFloat64) *int64 {
	if !v.Valid {
		return nil
	}
	n := int64(v.Float64)
	return &n
}

func iptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	n := v.Int64
	return &n
}
