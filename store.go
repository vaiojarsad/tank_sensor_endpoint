package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type reading struct {
	ID              int64     `json:"id"`
	DeviceID        string    `json:"device_id"`
	Sensor          string    `json:"sensor"`
	DistanceMM      int       `json:"distance_mm"`
	TeachConfidence int       `json:"teach_confidence"`
	BootCount       int64     `json:"boot_count"`
	InsertedAt      time.Time `json:"inserted_at"`
}

type readingInput struct {
	DeviceID        string `json:"device_id"`
	Sensor          string `json:"sensor"`
	DistanceMM      int    `json:"distance_mm"`
	TeachConfidence int    `json:"teach_confidence"`
	BootCount       int64  `json:"boot_count"`
}

type readingFilter struct {
	DeviceID      string
	InsertedAt    *time.Time
	InsertedFrom  *time.Time
	InsertedTo    *time.Time
	DistanceMM    *int
	MinDistanceMM *int
	MaxDistanceMM *int
	Limit         int
	Offset        int
}

type store struct{ db *sql.DB }

const schema = `
CREATE TABLE IF NOT EXISTS readings (
    id INTEGER PRIMARY KEY,
    device_id TEXT NOT NULL CHECK (length(device_id) BETWEEN 1 AND 128),
    sensor TEXT NOT NULL CHECK (length(sensor) BETWEEN 1 AND 64),
    distance_mm INTEGER NOT NULL CHECK (distance_mm BETWEEN 50 AND 5000),
    teach_confidence INTEGER NOT NULL CHECK (teach_confidence BETWEEN 0 AND 999),
    boot_count INTEGER NOT NULL CHECK (boot_count >= 0),
    inserted_at_us INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS readings_device_id_id ON readings(device_id, id DESC);
CREATE INDEX IF NOT EXISTS readings_inserted_at_us ON readings(inserted_at_us);
CREATE INDEX IF NOT EXISTS readings_distance_mm ON readings(distance_mm);
`

const readingColumns = "id, device_id, sensor, distance_mm, teach_confidence, boot_count, inserted_at_us"

func openStore(ctx context.Context, path string) (*store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	// Una sola conexión mantiene PRAGMA busy_timeout y evita competencia entre
	// escrituras. Para la frecuencia del sensor es suficiente.
	db.SetMaxOpenConns(1)
	if _, err = db.ExecContext(ctx, "PRAGMA busy_timeout = 5000"); err == nil {
		_, err = db.ExecContext(ctx, "PRAGMA journal_mode = WAL")
	}
	if err == nil {
		_, err = db.ExecContext(ctx, schema)
	}
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &store{db: db}, nil
}

func (s *store) Close() error { return s.db.Close() }

func (s *store) insert(ctx context.Context, input readingInput) (reading, error) {
	now := time.Now().UTC().Truncate(time.Microsecond)
	result, err := s.db.ExecContext(ctx, `INSERT INTO readings
        (device_id, sensor, distance_mm, teach_confidence, boot_count, inserted_at_us)
        VALUES (?, ?, ?, ?, ?, ?)`, input.DeviceID, input.Sensor, input.DistanceMM,
		input.TeachConfidence, input.BootCount, now.UnixMicro())
	if err != nil {
		return reading{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return reading{}, err
	}
	return reading{id, input.DeviceID, input.Sensor, input.DistanceMM,
		input.TeachConfidence, input.BootCount, now}, nil
}

func scanReading(scanner interface{ Scan(...any) error }) (reading, error) {
	var item reading
	var timestamp int64
	err := scanner.Scan(&item.ID, &item.DeviceID, &item.Sensor, &item.DistanceMM,
		&item.TeachConfidence, &item.BootCount, &timestamp)
	if err != nil {
		return reading{}, err
	}
	item.InsertedAt = time.UnixMicro(timestamp).UTC()
	return item, nil
}

func (s *store) get(ctx context.Context, id int64) (reading, error) {
	row := s.db.QueryRowContext(ctx, "SELECT "+readingColumns+" FROM readings WHERE id = ?", id)
	return scanReading(row)
}

func (s *store) list(ctx context.Context, filter readingFilter) ([]reading, error) {
	var query strings.Builder
	query.WriteString("SELECT " + readingColumns + " FROM readings WHERE 1=1")
	args := make([]any, 0, 10)
	add := func(clause string, value any) {
		query.WriteString(" AND ")
		query.WriteString(clause)
		args = append(args, value)
	}
	if filter.DeviceID != "" {
		add("device_id = ?", filter.DeviceID)
	}
	if filter.InsertedAt != nil {
		add("inserted_at_us = ?", filter.InsertedAt.UnixMicro())
	}
	if filter.InsertedFrom != nil {
		add("inserted_at_us >= ?", filter.InsertedFrom.UnixMicro())
	}
	if filter.InsertedTo != nil {
		add("inserted_at_us <= ?", filter.InsertedTo.UnixMicro())
	}
	if filter.DistanceMM != nil {
		add("distance_mm = ?", *filter.DistanceMM)
	}
	if filter.MinDistanceMM != nil {
		add("distance_mm >= ?", *filter.MinDistanceMM)
	}
	if filter.MaxDistanceMM != nil {
		add("distance_mm <= ?", *filter.MaxDistanceMM)
	}
	query.WriteString(" ORDER BY id DESC LIMIT ? OFFSET ?")
	args = append(args, filter.Limit, filter.Offset)
	rows, err := s.db.QueryContext(ctx, query.String(), args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]reading, 0)
	for rows.Next() {
		item, err := scanReading(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return items, nil
}

func isNotFound(err error) bool { return errors.Is(err, sql.ErrNoRows) }

func validateInput(input readingInput) error {
	if input.DeviceID == "" || len(input.DeviceID) > 128 {
		return fmt.Errorf("device_id debe tener entre 1 y 128 caracteres")
	}
	if input.Sensor == "" || len(input.Sensor) > 64 {
		return fmt.Errorf("sensor debe tener entre 1 y 64 caracteres")
	}
	if input.DistanceMM < 50 || input.DistanceMM > 5000 {
		return fmt.Errorf("distance_mm debe estar entre 50 y 5000")
	}
	if input.TeachConfidence < 0 || input.TeachConfidence > 999 {
		return fmt.Errorf("teach_confidence debe estar entre 0 y 999")
	}
	if input.BootCount < 0 {
		return fmt.Errorf("boot_count no puede ser negativo")
	}
	return nil
}
