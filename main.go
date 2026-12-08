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

type application struct {
	database  *pgxpool.Pool
	templates *template.Template
	webDev    bool
	history   historySubscribers
}

const sessionCookieName = "weblab_session_id"
const templateFiles = "web/templates/*.html"
const maxBatchPoints = 500

var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_]{3,32}$`)
var requestKeyPattern = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,128}$`)
var errRequestKeyConflict = errors.New("ключ Idempotency-Key уже использован для другого запроса")
var allowedRadii = []float64{1, 1.5, 2, 2.5, 3}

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
	} else if !slices.Contains(allowedRadii, r.R) {
		return errors.New("недопустимое значение R")
	}
	return nil
}

func (app *application) renderTemplate(w http.ResponseWriter, name string, data any) {
	pageTemplates := app.templates
	if app.webDev {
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

func (app *application) createSession(w http.ResponseWriter, userID int64) error {
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return err
	}

	token := base64.RawURLEncoding.EncodeToString(tokenBytes)
	expires := time.Now().Add(24 * time.Hour)

	_, err := app.database.Exec(context.Background(), `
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

func (app *application) currentUser(r *http.Request) (User, error) {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return User{}, err
	}

	var user User
	err = app.database.QueryRow(r.Context(), `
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

func (app *application) requireUser(w http.ResponseWriter, r *http.Request) (User, bool) {
	user, err := app.currentUser(r)
	if err == nil {
		return user, true
	}

	if errors.Is(err, context.Canceled) {
		return User{}, false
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
func (app *application) usersHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := app.requireUser(w, r)
	if !ok {
		return
	}
	if !user.IsAdmin {
		http.Error(w, "требуются права администратора", http.StatusForbidden)
		return
	}
    app.renderTemplate(w, "users.html", PageData{User: user})

}

func (app *application) loginHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if _, err := app.currentUser(r); err == nil {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		app.renderTemplate(w, "login.html", PageData{})
		return
	}

	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		app.renderTemplate(w, "login.html", PageData{Error: "Не удалось прочитать форму"})
		return
	}

	username := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")

	var user User
	var passwordHash string
	err := app.database.QueryRow(r.Context(), `
		SELECT id, username, password_hash, is_admin
		FROM users
		WHERE username = $1
	`, username).Scan(&user.ID, &user.Username, &passwordHash, &user.IsAdmin)
	if errors.Is(err, pgx.ErrNoRows) {
		app.renderTemplate(w, "login.html", PageData{Error: "Неверный логин или пароль"})
		return
	}
	if err != nil {
		log.Println("ошибка входа:", err)
		http.Error(w, "не удалось выполнить вход", http.StatusInternalServerError)
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(password)) != nil {
		app.renderTemplate(w, "login.html", PageData{Error: "Неверный логин или пароль"})
		return
	}

	if err := app.createSession(w, user.ID); err != nil {
		log.Println("ошибка создания сессии:", err)
		http.Error(w, "не удалось создать сессию", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (app *application) registerHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		if _, err := app.currentUser(r); err == nil {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		app.renderTemplate(w, "register.html", PageData{})
		return
	}

	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if err := r.ParseForm(); err != nil {
		app.renderTemplate(w, "register.html", PageData{Error: "Не удалось прочитать форму"})
		return
	}

	username := strings.TrimSpace(r.PostFormValue("username"))
	password := r.PostFormValue("password")
	passwordRepeat := r.PostFormValue("password_repeat")

	if !usernamePattern.MatchString(username) {
		app.renderTemplate(w, "register.html", PageData{Error: "Логин должен содержать от 3 до 32 латинских букв, цифр или _"})
		return
	}
	if len(password) < 6 || len(password) > 72 {
		app.renderTemplate(w, "register.html", PageData{Error: "Пароль должен содержать от 6 до 72 символов"})
		return
	}
	if password != passwordRepeat {
		app.renderTemplate(w, "register.html", PageData{Error: "Пароли не совпадают"})
		return
	}

	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		http.Error(w, "не удалось обработать пароль", http.StatusInternalServerError)
		return
	}

	var userID int64
	err = app.database.QueryRow(r.Context(), `
		INSERT INTO users (username, password_hash)
		VALUES ($1, $2)
		RETURNING id
	`, username, string(passwordHash)).Scan(&userID)
	if err != nil {
		var pgError *pgconn.PgError
		if errors.As(err, &pgError) && pgError.Code == "23505" {
			app.renderTemplate(w, "register.html", PageData{Error: "Пользователь с таким логином уже существует"})
			return
		}
		log.Println("ошибка регистрации:", err)
		http.Error(w, "не удалось зарегистрировать пользователя", http.StatusInternalServerError)
		return
	}

	if err := app.createSession(w, userID); err != nil {
		log.Println("ошибка создания сессии:", err)
		http.Error(w, "не удалось создать сессию", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (app *application) logoutHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	if cookie, err := r.Cookie(sessionCookieName); err == nil {
		if _, err := app.database.Exec(r.Context(), `DELETE FROM sessions WHERE token = $1`, cookie.Value); err != nil {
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

func (app *application) ensureAdmin(ctx context.Context) error {
	username := strings.TrimSpace(os.Getenv("ADMIN_USERNAME"))
	password := os.Getenv("ADMIN_PASSWORD")
	if username == "" || password == "" {
		return nil
	}

	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}

	_, err = app.database.Exec(ctx, `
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

func (app *application) checkAndSaveResults(ctx context.Context, userID int64, results []Result, batch bool, requestKey string, start time.Time) ([]byte, error) {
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

	tx, err := app.database.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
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
	app.history.notify(userID)
	return resultJSON, nil
}

func (app *application) checkHandler(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	user, ok := app.requireUser(w, r)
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
			writeAPIError(w, "Нужен один корректный Idempotency-Key", http.StatusBadRequest)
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

	resultJSON, err := app.checkAndSaveResults(r.Context(), user.ID, results, batch, requestKey, start)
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

func main() {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		databaseURL = "postgres://weblab:weblab@localhost:5432/weblab?sslmode=disable"
	}

	database, err := pgxpool.New(context.Background(), databaseURL)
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
	templates, err := template.ParseGlob(templateFiles)
	if err != nil {
		log.Fatal(err)
	}

	app := &application{
		database:  database,
		templates: templates,
		webDev:    os.Getenv("WEB_DEV") == "1",
	}
	if err := app.ensureAdmin(context.Background()); err != nil {
		log.Fatal(err)
	}

	mux := app.routes()
	port := os.Getenv("HTTP_PORT")
	if port == "" {
		port = "8080"
	}
	server := &http.Server{
		Addr:              ":" + port,
		Handler:           http.NewCrossOriginProtection().Handler(mux),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Println("HTTP-сервер слушает", server.Addr)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func (app *application) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		user, ok := app.requireUser(w, r)
		if !ok {
			return
		}
		area, err := currentArea(r.Context(), app.database)
		if err != nil {
			log.Println("ошибка чтения версии области:", err)
			http.Error(w, "не удалось загрузить область", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		app.renderTemplate(w, "index.html", PageData{User: user, Area: area})
	})
	mux.HandleFunc("GET /admin/area", app.areaHandler)
	mux.HandleFunc("POST /admin/area", app.areaHandler)
	mux.HandleFunc("/login", app.loginHandler)
	mux.HandleFunc("GET /admin/users", app.usersHandler)
	mux.HandleFunc("/register", app.registerHandler)
	mux.HandleFunc("/logout", app.logoutHandler)
	staticFiles := http.StripPrefix("/static/", http.FileServer(http.Dir("web/static")))
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		if app.webDev {
			w.Header().Set("Cache-Control", "no-store")
		}
		staticFiles.ServeHTTP(w, r)
	})
	api := http.NewServeMux()
	api.HandleFunc("/api/check", app.checkHandler)
	api.HandleFunc("/api/check/batch", app.checkHandler)
	api.HandleFunc("/api/results", app.resultsHandler)
	api.HandleFunc("/api/results.csv", app.exportResultsHandler)
	api.HandleFunc("/api/results.json", app.resultsHandler)
	api.HandleFunc("GET /api/history/ws", app.historySocketHandler)
	mux.Handle("/api/", api)
	return mux
}

//docker compose up --build -d


//мне необходимо сделать все запросы идемпотичными