package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type api struct{ store *store }

func newHandler(store *store) http.Handler {
	a := &api{store: store}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /readings", a.create)
	mux.HandleFunc("GET /readings", a.list)
	mux.HandleFunc("GET /readings/{id}", a.get)
	return mux
}

func (a *api) create(w http.ResponseWriter, r *http.Request) {
	if !strings.EqualFold(strings.TrimSpace(strings.Split(r.Header.Get("Content-Type"), ";")[0]), "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type debe ser application/json")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var input readingInput
	if err := decoder.Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "JSON inválido: "+err.Error())
		return
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, "el cuerpo debe contener un único objeto JSON")
		return
	}
	input.DeviceID = strings.TrimSpace(input.DeviceID)
	input.Sensor = strings.TrimSpace(input.Sensor)
	if err := validateInput(input); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	item, err := a.store.insert(ctx, input)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	w.Header().Set("Location", fmt.Sprintf("/readings/%d", item.ID))
	writeJSON(w, http.StatusCreated, item)
}

func (a *api) get(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "id debe ser un entero positivo")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	item, err := a.store.get(ctx, id)
	if isNotFound(err) {
		writeError(w, http.StatusNotFound, "lectura no encontrada")
		return
	}
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (a *api) list(w http.ResponseWriter, r *http.Request) {
	filter, err := parseFilter(r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	items, err := a.store.list(ctx, filter)
	if err != nil {
		writeStoreError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Readings []reading `json:"readings"`
	}{Readings: items})
}

func parseFilter(values url.Values) (readingFilter, error) {
	allowed := map[string]bool{
		"device_id": true, "inserted_at": true, "inserted_from": true,
		"inserted_to": true, "distance_mm": true, "min_distance_mm": true,
		"max_distance_mm": true, "limit": true, "offset": true,
	}
	for key, list := range values {
		if !allowed[key] {
			return readingFilter{}, fmt.Errorf("filtro desconocido: %s", key)
		}
		if len(list) != 1 || strings.TrimSpace(list[0]) == "" {
			return readingFilter{}, fmt.Errorf("%s debe tener un único valor no vacío", key)
		}
	}
	f := readingFilter{Limit: 100}
	f.DeviceID = values.Get("device_id")
	if len(f.DeviceID) > 128 {
		return f, fmt.Errorf("device_id supera 128 caracteres")
	}
	for _, item := range []struct {
		key string
		dst **time.Time
	}{
		{"inserted_at", &f.InsertedAt},
		{"inserted_from", &f.InsertedFrom},
		{"inserted_to", &f.InsertedTo},
	} {
		if value := values.Get(item.key); value != "" {
			parsed, err := time.Parse(time.RFC3339Nano, value)
			if err != nil {
				return f, fmt.Errorf("%s debe usar RFC3339", item.key)
			}
			utc := parsed.UTC()
			*item.dst = &utc
		}
	}
	for _, item := range []struct {
		key string
		dst **int
	}{
		{"distance_mm", &f.DistanceMM},
		{"min_distance_mm", &f.MinDistanceMM},
		{"max_distance_mm", &f.MaxDistanceMM},
	} {
		if value := values.Get(item.key); value != "" {
			n, err := strconv.Atoi(value)
			if err != nil || n < 50 || n > 5000 {
				return f, fmt.Errorf("%s debe estar entre 50 y 5000", item.key)
			}
			*item.dst = &n
		}
	}
	if value := values.Get("limit"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 1000 {
			return f, fmt.Errorf("limit debe estar entre 1 y 1000")
		}
		f.Limit = n
	}
	if value := values.Get("offset"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 {
			return f, fmt.Errorf("offset debe ser un entero no negativo")
		}
		f.Offset = n
	}
	if f.InsertedFrom != nil && f.InsertedTo != nil && f.InsertedFrom.After(*f.InsertedTo) {
		return f, fmt.Errorf("inserted_from no puede ser posterior a inserted_to")
	}
	if f.MinDistanceMM != nil && f.MaxDistanceMM != nil && *f.MinDistanceMM > *f.MaxDistanceMM {
		return f, fmt.Errorf("min_distance_mm no puede superar max_distance_mm")
	}
	return f, nil
}

func writeStoreError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, context.Canceled) || r.Context().Err() != nil {
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		writeError(w, http.StatusGatewayTimeout, "tiempo de espera agotado")
		return
	}
	log.Printf("Error de base de datos: %v", err)
	writeError(w, http.StatusInternalServerError, "error de base de datos")
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, struct {
		Error string `json:"error"`
	}{Error: message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
