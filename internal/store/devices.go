package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/NickAwrist/music-hub/internal/fault"
	"github.com/NickAwrist/music-hub/internal/pairing"
)

func (s *Store) AddDevice(ctx context.Context, d pairing.Device, keyHash string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO devices (id, name, key_hash, paired_at) VALUES (?, ?, ?, ?)`,
		d.ID, d.Name, keyHash, d.PairedAt.UnixMilli())
	return err
}

func (s *Store) Devices(ctx context.Context) ([]pairing.Device, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, paired_at FROM devices ORDER BY paired_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var all []pairing.Device
	for rows.Next() {
		var d pairing.Device
		var pairedAt int64
		if err := rows.Scan(&d.ID, &d.Name, &pairedAt); err != nil {
			return nil, err
		}
		d.PairedAt = time.UnixMilli(pairedAt)
		all = append(all, d)
	}
	return all, rows.Err()
}

func (s *Store) DeviceByKey(ctx context.Context, keyHash string) (pairing.Device, error) {
	var d pairing.Device
	var pairedAt int64
	err := s.db.QueryRowContext(ctx, `SELECT id, name, paired_at FROM devices WHERE key_hash = ?`, keyHash).
		Scan(&d.ID, &d.Name, &pairedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return pairing.Device{}, fault.New(fault.NotFound, "store.device", "No device has that key.")
	}
	d.PairedAt = time.UnixMilli(pairedAt)
	return d, err
}

func (s *Store) RemoveDevice(ctx context.Context, deviceID string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM devices WHERE id = ?`, deviceID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n == 0 {
		return fault.New(fault.NotFound, "store.device", "There is no device %q.", deviceID)
	}
	return err
}
