package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"math"
	"mime"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

type Result struct {
	X               float64     `json:"x"`
	Y               float64     `json:"y"`
	R               float64     `json:"r"`
	Hit             bool        `json:"hit"`
	Timestamp       int64       `json:"timestamp"`
	ExecutionTimeMS float64     `json:"execution_time_ms"`
	Area            AreaVersion `json:"area"`
}

type User struct {
	ID       int64
	Username string
	IsAdmin  bool
}

type PageData struct {
	User  User
	Error string
	Area  AreaVersion
}

//go:embed archive/dots.sql
var resultsMigration string

var database *pgxpool.Pool
var templates *template.Template
var webDev = os.Getenv("WEB_DEV") == "1"

const sessionCookieName = "session_id"
const templateFiles = "web/templates/*.html"
const maxBatchPoints = 500

var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_]{3,32}$`)
var requestKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
var errRequestKeyConflict = errors.New("ключ Idempotency-Key уже использован для другого запроса")

func (r *Result) calculateHit() {
	angle := r.Area.Angle * math.Pi / 180
	sin, cos := math.Sincos(angle)
	dx, dy := r.X-r.Area.ShiftX, r.Y-r.Area.ShiftY
	x, y := cos*dx+sin*dy, -sin*dx+cos*dy

	const epsilon = 1e-10
	inSquare := x >= -epsilon && x <= r.R+epsilon && y >= -epsilon && y <= r.R+epsilon
	inTriangle := x >= -r.R/2-epsilon && x <= epsilon && y >= -epsilon && y <= 2*x+r.R+epsilon
	inCircle := x >= -epsilon && y <= epsilon && math.Hypot(x, y) <= r.R/2+epsilon
	r.Hit = inSquare || inTriangle || inCircle
}

func (r Result) validate() error {
	if math.IsNaN(r.X) || math.IsNaN(r.Y) || math.IsNaN(r.R) || math.IsInf(r.X, 0) || math.IsInf(r.Y, 0) || math.IsInf(r.R, 0) {
		return errors.New("поля содержат NaN или бесконечности")
	} else if r.X < -3 || r.X > 3 {
		return errors.New("недопустимое значение X")
	} else if !slices.Contains([]float64{-2, -1.5, -1, -0.5, 0, 0.5, 1, 1.5, 2}, r.Y) {
		return errors.New("недопустимое значение Y")
	} else if !slices.Contains([]float64{1, 1.5, 2, 2.5, 3}, r.R) {
		return errors.New("недопустимое значение R")
	}
	return nil
}

func renderTemplate(w http.ResponseWriter, name string, data any) {
	pageTemplates := templates
	if webDev {
		w.Header().Set("Cache-Control", "no-store")
		var err error
		pageTemplates, err = template.ParseGlob(templateFiles)
		if err != nil {
			log.Println("ошибка чтения шаблонов:", err)
			http.Error(w, "не удалось прочитать шаблоны", http.StatusInternalServerError)
			return
		}
	}

	if err := pageTemplates.ExecuteTemplate(w, name, data); err != nil {
		log.Println("ошибка формирования страницы:", err)
		http.Error(w, "не удалось сформировать страницу", http.StatusInternalServerError)
	}
}

func createSession(w http.ResponseWriter, userID int64) error {
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return err
	}

	token := base64.RawURLEncoding.EncodeToString(tokenBytes)
	expires := time.Now().Add(24 * time.Hour)

	_, err := database.Exec(context.Background(), `
		INSERT INTO sessions (token, user_id, expires_at)
		VALUES ($1, $2, $3)
	`, token, userID, expires.UnixMilli())
	if err != nil {
		return err
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		MaxAge:   int((24 * time.Hour).Seconds()),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}

func currentUser(r *http.Request) (User, error) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return User{}, err
	}

	var user User
	err = database.QueryRow(r.Context(), `
		SELECT users.id, users.username, users.is_admin
		FROM sessions
		JOIN users ON users.id = sessions.user_id
		WHERE sessions.token = $1 AND sessions.expires_at > $2
	`, cookie.Value, time.Now().UnixMilli()).Scan(
		&user.ID,
		&user.Username,
		&user.IsAdmin,
	)
	return user, err
}

func requireUser(w http.ResponseWriter, r *http.Request) (User, bool) {
	user, err := currentUser(r)
	if err == nil {
		return user, true
	}

	apiRequest := strings.HasPrefix(r.URL.Path, "/api/")
	if !errors.Is(err, http.ErrNoCookie) && !errors.Is(err, pgx.ErrNoRows) {
		log.Println("ошибка проверки сессии:", err)
		if apiRequest {
			writeAPIError(w, "не удалось проверить сессию", http.StatusInternalServerError)
		} else {
			http.Error(w, "не удалось проверить сессию", http.StatusInternalServerError)
		}
		return User{}, false
	}

	if apiRequest {
		writeAPIError(w, "требуется авторизация", http.StatusUnauthorized)
	} else {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	}
	return User{}, false
}

func loginHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if _, err := currentUser(r); err == nil {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		renderTemplate(w, "login.html", PageData{})
		return
	}

	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		renderTemplate(w, "login.html", PageData{Error: "Не удалось прочитать форму"})
		return
	}

	username := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")

	var user User
	var passwordHash string
	err := database.QueryRow(r.Context(), `
		SELECT id, username, password_hash, is_admin
		FROM users
		WHERE username = $1
	`, username).Scan(&user.ID, &user.Username, &passwordHash, &user.IsAdmin)
	if errors.Is(err, pgx.ErrNoRows) {
		renderTemplate(w, "login.html", PageData{Error: "Неверный логин или пароль"})
		return
	}
	if err != nil {
		log.Println("ошибка входа:", err)
		http.Error(w, "не удалось выполнить вход", http.StatusInternalServerError)
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(password)) != nil {
		renderTemplate(w, "login.html", PageData{Error: "Неверный логин или пароль"})
		return
	}

	if err := createSession(w, user.ID); err != nil {
		log.Println("ошибка создания сессии:", err)
		http.Error(w, "не удалось создать сессию", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func registerHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if _, err := currentUser(r); err == nil {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		renderTemplate(w, "register.html", PageData{})
		return
	}

	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		renderTemplate(w, "register.html", PageData{Error: "Не удалось прочитать форму"})
		return
	}

	username := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	passwordRepeat := r.PostFormValue("password_repeat")

	if !usernamePattern.MatchString(username) {
		renderTemplate(w, "register.html", PageData{Error: "Логин должен содержать от 3 до 32 латинских букв, цифр или _"})
		return
	}
	if len(password) < 6 || len(password) > 72 {
		renderTemplate(w, "register.html", PageData{Error: "Пароль должен содержать от 6 до 72 символов"})
		return
	}
	if password != passwordRepeat {
		renderTemplate(w, "register.html", PageData{Error: "Пароли не совпадают"})
		return
	}

	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		http.Error(w, "не удалось обработать пароль", http.StatusInternalServerError)
		return
	}

	var userID int64
	err = database.QueryRow(r.Context(), `
		INSERT INTO users (username, password_hash)
		VALUES ($1, $2)
		RETURNING id
	`, username, string(passwordHash)).Scan(&userID)
	if err != nil {
		var pgError *pgconn.PgError
		if errors.As(err, &pgError) && pgError.Code == "23505" {
			renderTemplate(w, "register.html", PageData{Error: "Пользователь с таким логином уже существует"})
			return
		}
		log.Println("ошибка регистрации:", err)
		http.Error(w, "не удалось зарегистрировать пользователя", http.StatusInternalServerError)
		return
	}

	if err := createSession(w, userID); err != nil {
		log.Println("ошибка создания сессии:", err)
		http.Error(w, "не удалось создать сессию", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func logoutHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		if _, err := database.Exec(r.Context(), `DELETE FROM sessions WHERE token = $1`, cookie.Value); err != nil {
			log.Println("ошибка удаления сессии:", err)
		}
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(1, 0),
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func ensureAdmin(ctx context.Context) error {
	username := strings.TrimSpace(os.Getenv("ADMIN_USERNAME"))
	password := os.Getenv("ADMIN_PASSWORD")
	if username == "" || password == "" {
		return nil
	}

	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	_, err = database.Exec(ctx, `
		INSERT INTO users (username, password_hash, is_admin)
		VALUES ($1, $2, TRUE)
		ON CONFLICT (username) DO UPDATE
		SET password_hash = EXCLUDED.password_hash, is_admin = TRUE
	`, username, string(passwordHash))
	return err
}

func readNumber(r *http.Request, name string) (float64, error) {
	err := r.ParseForm()
	if err != nil {
		return 0, err
	}
	values := r.PostForm[name]
	if len(values) != 1 {
		return 0, fmt.Errorf("поле %s должно быть передано ровно один раз", name)
	}
	v := strings.TrimSpace(values[0])
	v = strings.ReplaceAll(v, ",", ".")
	num, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return 0, err
	}
	return num, nil
}

func writeAPIError(w http.ResponseWriter, message string, status int) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(map[string]string{"error": message}); err != nil {
		log.Println("ошибка отправки ответа:", err)
	}
}

func decodeCheckJSON(body io.Reader, value any) error {
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return fmt.Errorf("некорректный JSON: %w", err)
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		if err != nil {
			return fmt.Errorf("некорректный JSON: %w", err)
		}
		return errors.New("ожидается одно значение JSON")
	}
	return nil
}

func decodePoint(body io.Reader) (Result, error) {
	var point struct {
		X *float64 `json:"x"`
		Y *float64 `json:"y"`
		R *float64 `json:"r"`
	}
	if err := decodeCheckJSON(body, &point); err != nil {
		return Result{}, err
	}
	if point.X == nil || point.Y == nil || point.R == nil {
		return Result{}, errors.New("поля x, y и r обязательны и должны быть числами")
	}
	result := Result{X: *point.X, Y: *point.Y, R: *point.R}
	return result, result.validate()
}

func decodePoints(body io.Reader, batch bool) ([]Result, error) {
	if !batch {
		result, err := decodePoint(body)
		if err != nil {
			return nil, err
		}
		return []Result{result}, nil
	}

	var points []json.RawMessage
	if err := decodeCheckJSON(body, &points); err != nil {
		return nil, err
	}
	if len(points) == 0 || len(points) > maxBatchPoints {
		return nil, fmt.Errorf("пакет должен содержать от 1 до %d точек", maxBatchPoints)
	}

	results := make([]Result, len(points))
	for i, point := range points {
		result, err := decodePoint(bytes.NewReader(point))
		if err != nil {
			return nil, fmt.Errorf("точка №%d: %w", i+1, err)
		}
		results[i] = result
	}
	return results, nil
}

func checkAndSaveResults(ctx context.Context, userID int64, results []Result, batch bool, requestKey string, start time.Time) ([]byte, error) {
	var requestHash [sha256.Size]byte
	if requestKey != "" {
		points := make([][3]float64, len(results))
		for i, point := range results {
			points[i] = [3]float64{point.X + 0, point.Y + 0, point.R}
		}
		var content any = points
		if !batch {
			content = points[0]
		}
		payload, err := json.Marshal(content)
		if err != nil {
			return nil, err
		}
		requestHash = sha256.Sum256(payload)
	}

	tx, err := database.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	if requestKey != "" {
		inserted, err := tx.Exec(ctx, `
			INSERT INTO check_requests (user_id, request_key, request_hash, response)
			VALUES ($1, $2, $3, ''::bytea)
			ON CONFLICT (user_id, request_key) DO NOTHING
		`, userID, requestKey, requestHash[:])
		if err != nil {
			return nil, err
		}
		if inserted.RowsAffected() == 0 {
			var savedHash, savedResponse []byte
			err := tx.QueryRow(ctx, `
				SELECT request_hash, response FROM check_requests
				WHERE user_id = $1 AND request_key = $2
			`, userID, requestKey).Scan(&savedHash, &savedResponse)
			if err != nil {
				return nil, err
			}
			if !bytes.Equal(savedHash, requestHash[:]) {
				return nil, errRequestKeyConflict
			}
			return savedResponse, nil
		}
	}

	area, err := currentArea(ctx, tx)
	if err != nil {
		return nil, fmt.Errorf("чтение версии области: %w", err)
	}
	for i := range results {
		result := &results[i]
		result.Area = area
		result.calculateHit()
		result.Timestamp = start.UnixMilli()
		result.ExecutionTimeMS = time.Since(start).Seconds() * 1000
	}

	for _, result := range results {
		_, err := tx.Exec(ctx, `
			INSERT INTO results (user_id, x, y, r, hit, timestamp, execution_time_ms, area_version_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		`, userID, result.X, result.Y, result.R, result.Hit, result.Timestamp, result.ExecutionTimeMS, result.Area.ID)
		if err != nil {
			return nil, err
		}
	}

	var response any = results
	if !batch {
		response = results[0]
	}
	resultJSON, err := json.Marshal(response)
	if err != nil {
		return nil, err
	}
	if requestKey != "" {
		if _, err := tx.Exec(ctx, `
			UPDATE check_requests SET response = $3 WHERE user_id = $1 AND request_key = $2
		`, userID, requestKey, resultJSON); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return resultJSON, nil
}

func checkHandler(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	user, ok := requireUser(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeAPIError(w, "метод запроса должен быть POST", http.StatusMethodNotAllowed)
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeAPIError(w, "отправьте запрос с Content-Type: application/json", http.StatusUnsupportedMediaType)
		return
	}

	batch := r.URL.Path == "/api/check/batch"
	var bodyLimit int64 = 4096
	if batch {
		bodyLimit = 256 * 1024
	}

	var requestKey string
	keys := r.Header.Values("Idempotency-Key")
	if batch || len(keys) != 0 {
		if len(keys) != 1 || !requestKeyPattern.MatchString(keys[0]) {
			writeAPIError(w, "передайте один Idempotency-Key длиной от 1 до 128 символов (буквы A–Z, a–z, цифры или ._:-)", http.StatusBadRequest)
			return
		}
		requestKey = keys[0]
	}
	results, err := decodePoints(http.MaxBytesReader(w, r.Body, bodyLimit), batch)
	if err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			writeAPIError(w, "слишком большое тело запроса", http.StatusRequestEntityTooLarge)
		} else {
			writeAPIError(w, err.Error(), http.StatusBadRequest)
		}
		return
	}

	resultJSON, err := checkAndSaveResults(r.Context(), user.ID, results, batch, requestKey, start)
	if errors.Is(err, errRequestKeyConflict) {
		writeAPIError(w, err.Error(), http.StatusConflict)
		return
	}
	if err != nil {
		log.Println("ошибка сохранения результата:", err)
		writeAPIError(w, "не удалось сохранить результат", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(resultJSON); err != nil {
		log.Println("ошибка отправки ответа:", err)
	}
}

func resultsHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := requireUser(w, r)
	if !ok {
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	query := r.URL.Query()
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

	statement := `
		SELECT x, y, r, hit, timestamp, execution_time_ms,
		       area_versions.id, shift_x, shift_y, angle
		FROM results
		JOIN area_versions ON area_versions.id = results.area_version_id
		WHERE results.user_id = $1
		  AND ($2::bigint IS NULL OR results.area_version_id = $2)
		  AND ($3::boolean IS NULL OR results.hit = $3)
		  AND ($4::bigint IS NULL OR results.timestamp >= $4)
		  AND ($5::bigint IS NULL OR results.timestamp <= $5)
		ORDER BY ` + column + " " + direction + ", results.id " + direction
	args := []any{user.ID, filters["area"], hit, from, to}
	if paginated {
		statement += " LIMIT $6 OFFSET $7"
		args = append(args, limit+1, (page-1)*limit)
	}

	rows, err := database.Query(r.Context(), statement, args...)
	if err != nil {
		log.Println("ошибка чтения истории:", err)
		http.Error(w, "не удалось загрузить историю", http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	results := make([]Result, 0)
	for rows.Next() {
		var result Result
		if err := rows.Scan(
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
		); err != nil {
			log.Println("ошибка чтения результата:", err)
			http.Error(w, "не удалось загрузить историю", http.StatusInternalServerError)
			return
		}
		results = append(results, result)
	}
	if err := rows.Err(); err != nil {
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
		response = struct {
			Results []Result `json:"results"`
			Page    int64    `json:"page"`
			HasNext bool     `json:"has_next"`
		}{results, page, hasNext}
	}

	resultsJSON, err := json.Marshal(response)
	if err != nil {
		http.Error(w, "не удалось сформировать историю", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(resultsJSON); err != nil {
		log.Println("ошибка отправки ответа:", err)
		return
	}
}

func main() {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		databaseURL = "postgres://weblab:weblab@localhost:5432/weblab?sslmode=disable"
	}

	var err error
	database, err = pgxpool.New(context.Background(), databaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer database.Close()

	if err := database.Ping(context.Background()); err != nil {
		log.Fatal(err)
	}
	if _, err := database.Exec(context.Background(), resultsMigration); err != nil {
		log.Fatal(err)
	}
	if err := ensureAdmin(context.Background()); err != nil {
		log.Fatal(err)
	}

	templates, err = template.ParseGlob(templateFiles)
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		user, ok := requireUser(w, r)
		if !ok {
			return
		}
		area, err := currentArea(r.Context(), database)
		if err != nil {
			log.Println("ошибка чтения версии области:", err)
			http.Error(w, "не удалось загрузить область", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		renderTemplate(w, "index.html", PageData{User: user, Area: area})
	})
	mux.HandleFunc("GET /admin/area", areaHandler)
	mux.HandleFunc("POST /admin/area", areaHandler)
	mux.HandleFunc("/login", loginHandler)
	mux.HandleFunc("/register", registerHandler)
	mux.HandleFunc("/logout", logoutHandler)
	staticFiles := http.StripPrefix("/static/", http.FileServer(http.Dir("web/static")))
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		if webDev {
			w.Header().Set("Cache-Control", "no-store")
		}
		staticFiles.ServeHTTP(w, r)
	})
	mux.HandleFunc("/api/check", checkHandler)
	mux.HandleFunc("/api/check/batch", checkHandler)
	mux.HandleFunc("/api/results", resultsHandler)

	server := &http.Server{
		Addr:              ":8080",
		Handler:           http.NewCrossOriginProtection().Handler(mux),
		ReadHeaderTimeout: 5 * time.Second,
	}

	log.Println("HTTP-сервер слушает :8080")
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

//docker compose up --build -d
