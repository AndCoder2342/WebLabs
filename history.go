package main

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"log"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

const selectResults = `
		SELECT x, y, r, hit, timestamp, execution_time_ms,
		       area_versions.id, shift_x, shift_y, angle
		FROM results
		JOIN area_versions ON area_versions.id = results.area_version_id
		WHERE results.user_id = $1`

func scanResult(row pgx.Row) (Result, error) {
	var result Result
	err := row.Scan(
		&result.X,
		&result.Y,
		&result.R,
		&result.Hit,
		&result.Timestamp,
		&result.ExecutionTimeMS,
		&result.Area.ID,
		&result.Area.ShiftX,
		&result.Area.ShiftY,
		&result.Area.Angle,
	)
	return result, err
}

func (app *application) resultsHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := app.requireUser(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	query := r.URL.Query()
	download := r.URL.Path == "/api/results.json"
	if download {
		query = nil
	}
	paginated := query.Has("page") || query.Has("limit")
	page := int64(1)
	var limit int64
	if paginated {
		var err error
		limit, err = strconv.ParseInt(query.Get("limit"), 10, 32)
		if err != nil || limit < 1 {
			writeAPIError(w, "передайте положительный целый размер страницы в limit", http.StatusBadRequest)
			return
		}
	}
	if query.Has("page") {
		var err error
		page, err = strconv.ParseInt(query.Get("page"), 10, 32)
		if err != nil || page < 1 {
			writeAPIError(w, "номер страницы должен быть положительным целым числом", http.StatusBadRequest)
			return
		}
	}

	column := "results.id"
	switch query.Get("sort") {
	case "":
		if paginated {
			column = "results.timestamp"
		}
	case "date":
		column = "results.timestamp"
	case "x":
		column = "results.x"
	case "y":
		column = "results.y"
	case "r":
		column = "results.r"
	default:
		writeAPIError(w, "неизвестное поле сортировки", http.StatusBadRequest)
		return
	}
	direction := "ASC"
	switch query.Get("order") {
	case "":
		if paginated {
			direction = "DESC"
		}
	case "asc":
	case "desc":
		direction = "DESC"
	default:
		writeAPIError(w, "неизвестное направление сортировки", http.StatusBadRequest)
		return
	}

	filters := make(map[string]*int64)
	for _, name := range []string{"area", "from", "to"} {
		if !query.Has(name) {
			continue
		}
		value, err := strconv.ParseInt(query.Get(name), 10, 64)
		if err != nil || value < 0 || (name == "area" && value == 0) {
			writeAPIError(w, "некорректное значение фильтра "+name, http.StatusBadRequest)
			return
		}
		filters[name] = &value
	}
	from, to := filters["from"], filters["to"]
	if from != nil && to != nil && *from > *to {
		writeAPIError(w, "начало периода должно быть раньше окончания", http.StatusBadRequest)
		return
	}
	var hit *bool
	switch query.Get("hit") {
	case "true", "false":
		value := query.Get("hit") == "true"
		hit = &value
	case "":
	default:
		writeAPIError(w, "некорректное значение фильтра hit", http.StatusBadRequest)
		return
	}

	var radius *float64
	if query.Has("radius") {
		value, err := strconv.ParseFloat(query.Get("radius"), 64)
		if err != nil || !slices.Contains(allowedRadii, value) {
			writeAPIError(w, "некорректный радиус", http.StatusBadRequest)
			return
		}
		radius = &value
	}
	statement := selectResults + `
		  AND ($2::bigint IS NULL OR results.area_version_id = $2)
		  AND ($3::boolean IS NULL OR results.hit = $3)
		  AND ($4::bigint IS NULL OR results.timestamp >= $4)
		  AND ($5::bigint IS NULL OR results.timestamp <= $5)
		  AND ($6::double precision IS NULL OR results.r = $6)
		ORDER BY ` + column + " " + direction + ", results.id " + direction
	args := []any{user.ID, filters["area"], hit, from, to, radius}
	if paginated {
		statement += " LIMIT $7 OFFSET $8"
		args = append(args, limit+1, (page-1)*limit)
	}

	rows, err := app.database.Query(r.Context(), statement, args...)
	if err != nil {
		if r.Context().Err() == context.Canceled {
			return
		}
		log.Println("ошибка чтения истории:", err)
		http.Error(w, "не удалось загрузить историю", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	results := make([]Result, 0)
	for rows.Next() {
		result, err := scanResult(rows)
		if err != nil {
			if r.Context().Err() == context.Canceled {
				return
			}
			log.Println("ошибка чтения результата:", err)
			http.Error(w, "не удалось загрузить историю", http.StatusInternalServerError)
			return
		}
		results = append(results, result)
	}
	if err := rows.Err(); err != nil {
		if r.Context().Err() == context.Canceled {
			return
		}
		log.Println("ошибка чтения истории:", err)
		http.Error(w, "не удалось загрузить историю", http.StatusInternalServerError)
		return
	}

	var response any = results
	if paginated {
		hasNext := int64(len(results)) > limit
		if hasNext {
			results = results[:limit]
		}
		data := struct {
			Results     []Result     `json:"results"`
			Page        int64        `json:"page"`
			HasNext     bool         `json:"has_next"`
			Versions    []int64      `json:"versions,omitempty"`
			CurrentArea *AreaVersion `json:"current_area,omitempty"`
		}{Results: results, Page: page, HasNext: hasNext}
		if page == 1 {
			versionRows, err := app.database.Query(r.Context(), `
				SELECT DISTINCT area_version_id
				FROM results
				WHERE user_id = $1 AND area_version_id IS NOT NULL
				ORDER BY area_version_id DESC
			`, user.ID)
			if err == nil {
				data.Versions, err = pgx.CollectRows(versionRows, pgx.RowTo[int64])
			}
			if err != nil {
				if r.Context().Err() == context.Canceled {
					return
				}
				log.Println("ошибка чтения списка версий:", err)
				writeAPIError(w, "не удалось загрузить список версий", http.StatusInternalServerError)
				return
			}
			area, err := currentArea(r.Context(), app.database)
			if err != nil {
				if r.Context().Err() == context.Canceled {
					return
				}
				log.Println("ошибка чтения версии области:", err)
				writeAPIError(w, "не удалось загрузить область", http.StatusInternalServerError)
				return
			}
			data.CurrentArea = &area
		}
		response = data
	}

	resultsJSON, err := json.Marshal(response)
	if err != nil {
		http.Error(w, "не удалось сформировать историю", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if download {
		w.Header().Set("Content-Disposition", `attachment; filename="results.json"`)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(resultsJSON); err != nil {
		if r.Context().Err() == context.Canceled {
			return
		}
		log.Println("ошибка отправки ответа:", err)
		return
	}
}

func (app *application) exportResultsHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := app.requireUser(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeAPIError(w, "метод запроса должен быть GET", http.StatusMethodNotAllowed)
		return
	}
	rows, err := app.database.Query(r.Context(), selectResults+" ORDER BY results.id", user.ID)
	if err != nil {
		log.Println("ошибка чтения истории для CSV:", err)
		writeAPIError(w, "не удалось экспортировать историю", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="results.csv"`)
	w.Header().Set("Cache-Control", "no-store")
	writer := csv.NewWriter(w)
	if err := writer.Write([]string{"x", "y", "r", "hit", "area_version", "timestamp", "execution_time_ms"}); err != nil {
		return
	}
	for rows.Next() {
		result, err := scanResult(rows)
		if err != nil {
			log.Println("ошибка чтения строки CSV:", err)
			panic(http.ErrAbortHandler)
		}
		if err := writer.Write([]string{
			strconv.FormatFloat(result.X, 'f', -1, 64),
			strconv.FormatFloat(result.Y, 'f', -1, 64),
			strconv.FormatFloat(result.R, 'f', -1, 64),
			strconv.FormatBool(result.Hit),
			strconv.FormatInt(result.Area.ID, 10),
			time.UnixMilli(result.Timestamp).UTC().Format(time.RFC3339Nano),
			strconv.FormatFloat(result.ExecutionTimeMS, 'f', -1, 64),
		}); err != nil {
			return
		}
	}
	if err := rows.Err(); err != nil {
		log.Println("ошибка выгрузки CSV:", err)
		panic(http.ErrAbortHandler)
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		log.Println("ошибка отправки CSV:", err)
	}
}
