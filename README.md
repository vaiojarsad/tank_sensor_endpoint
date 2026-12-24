# Tank sensor endpoint

API REST para guardar las lecturas del firmware ESP32-C3 de `tank_sensor`. Usa SQLite en un volumen Docker y una sola tabla de eventos. El servidor HTTP usa la biblioteca estándar de Go.

## Ejecutar

```sh
make build-docker
make run-docker
```

`run-docker` crea el volumen `tank-sensor-data` y publica el puerto 8080. Los eventos permanecen en el volumen aunque se elimine el contenedor. Para ejecutar sin Docker, configurá `DB_PATH` con una ruta escribible y ejecutá `go run .`.

Para guardar SQLite en una carpeta del host en vez de un volumen administrado por Docker:

```sh
mkdir -p data
docker run --rm --stop-timeout 15 -p 8080:8080 \
  --mount "type=bind,source=$(pwd)/data,target=/data" \
  tank-sensor-endpoint
```

La base queda en `data/readings.db`. La carpeta debe permitir escritura al usuario `10001` del contenedor.

Variables de entorno: `PORT` (8080), `DB_PATH` (`/data/readings.db`). También se puede pasar `-port` o consultar la versión con `-version`.

## API

### Insertar una lectura

`POST /readings`, con `Content-Type: application/json`:

```json
{"device_id":"tank-c3","sensor":"MB7851","distance_mm":1234,"teach_confidence":100,"boot_count":1}
```

Devuelve `201 Created`, la lectura creada con `id` y `inserted_at` UTC, y la cabecera `Location: /readings/{id}`. `device_id` identifica al dispositivo; `sensor` conserva el modelo. El servidor asigna `id` e `inserted_at`. Se aceptan distancias de 50 a 5000 mm, confianza de 0 a 999 y un contador de arranques no negativo.

### Consultar

- `GET /readings/{id}`: una lectura por ID. Devuelve `404` si no existe.
- `GET /readings`: lista ordenada del evento más reciente al más antiguo.

La lista admite filtros combinables: `device_id`, `inserted_at` (fecha exacta), `inserted_from`, `inserted_to`, `distance_mm`, `min_distance_mm`, `max_distance_mm`. Las fechas usan RFC3339, por ejemplo `2026-12-23T10:00:00Z`. Los límites de los rangos son inclusivos. `limit` vale 100 por defecto (máximo 1000) y `offset` vale 0 por defecto.

Ejemplo:

```sh
curl 'http://localhost:8080/readings?device_id=tank-c3&inserted_from=2026-12-01T00:00:00Z&min_distance_mm=500&limit=50'
```

El JSON de respuesta de la lista tiene la forma `{"readings":[...]}`. No se exponen operaciones de actualización ni eliminación.

## Imagen

`make build-docker` construye la imagen local. `make publish` publica una versión multi arquitectura en `19741976.xyz/tank-sensor-endpoint`, únicamente desde un checkout limpio con un tag `vMAJOR.MINOR.PATCH` en HEAD, como en el proyecto `sms`.
