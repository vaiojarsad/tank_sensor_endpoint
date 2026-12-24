package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestReadingsPersistAndFilter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "readings.db")
	store, err := openStore(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	handler := newHandler(store)
	post := func(device string, distance int) reading {
		t.Helper()
		body := fmt.Sprintf(`{"device_id":%q,"sensor":"MB7851","distance_mm":%d,"teach_confidence":100,"boot_count":1}`, device, distance)
		r := httptest.NewRequest(http.MethodPost, "/readings", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusCreated {
			t.Fatalf("POST: status=%d body=%s", w.Code, w.Body.String())
		}
		var item reading
		if err := json.Unmarshal(w.Body.Bytes(), &item); err != nil {
			t.Fatal(err)
		}
		if item.ID <= 0 || item.InsertedAt.IsZero() || w.Header().Get("Location") != fmt.Sprintf("/readings/%d", item.ID) {
			t.Fatalf("POST inválido: %+v, Location=%s", item, w.Header().Get("Location"))
		}
		return item
	}
	first := post("tank-c3", 1200)
	post("other", 1200)
	post("tank-c3", 900)

	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = openStore(context.Background(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	handler = newHandler(store)

	get := func(path string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != status {
			t.Fatalf("GET %s: status=%d body=%s", path, w.Code, w.Body.String())
		}
		return w
	}
	var byID reading
	if err := json.Unmarshal(get(fmt.Sprintf("/readings/%d", first.ID), http.StatusOK).Body.Bytes(), &byID); err != nil {
		t.Fatal(err)
	}
	if byID.ID != first.ID || byID.DistanceMM != first.DistanceMM || !byID.InsertedAt.Equal(first.InsertedAt) {
		t.Fatalf("lectura recuperada: %+v, esperada %+v", byID, first)
	}

	q := url.Values{}
	q.Set("device_id", "tank-c3")
	q.Set("distance_mm", "1200")
	q.Set("inserted_at", first.InsertedAt.Format(time.RFC3339Nano))
	q.Set("inserted_from", first.InsertedAt.Add(-time.Second).Format(time.RFC3339Nano))
	q.Set("inserted_to", first.InsertedAt.Add(time.Second).Format(time.RFC3339Nano))
	var result struct {
		Readings []reading `json:"readings"`
	}
	if err := json.Unmarshal(get("/readings?"+q.Encode(), http.StatusOK).Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Readings) != 1 || result.Readings[0].ID != first.ID {
		t.Fatalf("filtros combinados: %+v", result.Readings)
	}

	q = url.Values{}
	q.Set("device_id", "tank-c3")
	q.Set("min_distance_mm", "900")
	q.Set("max_distance_mm", "1200")
	q.Set("limit", "1")
	q.Set("offset", "1")
	if err := json.Unmarshal(get("/readings?"+q.Encode(), http.StatusOK).Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Readings) != 1 || result.Readings[0].ID != first.ID {
		t.Fatalf("rango y paginación: %+v", result.Readings)
	}

	get("/readings/999999", http.StatusNotFound)
	get("/readings?distance_mm=0", http.StatusBadRequest)
	get("/readings?unknown=x", http.StatusBadRequest)
	get("/readings?limit=1001", http.StatusBadRequest)
}

func TestCreateRejectsInvalidPayload(t *testing.T) {
	store, err := openStore(context.Background(), filepath.Join(t.TempDir(), "readings.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	handler := newHandler(store)
	for _, body := range []string{
		`{"device_id":"tank-c3","sensor":"MB7851","distance_mm":6500,"teach_confidence":100,"boot_count":1}`,
		`{"device_id":"tank-c3","sensor":"MB7851","distance_mm":1200,"teach_confidence":100,"boot_count":1,"extra":1}`,
		`{"device_id":"tank-c3","sensor":"MB7851","distance_mm":1200,"teach_confidence":100,"boot_count":1} {}`,
	} {
		r := httptest.NewRequest(http.MethodPost, "/readings", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("body=%s: status=%d response=%s", body, w.Code, w.Body.String())
		}
	}
}
