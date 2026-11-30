package main

import (
	"context"
	"crypto/rand"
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

var usernamePattern = regexp.MustCompile(`^[a-zA-Z0-9_]{3,32}$`)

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

func decodePoint(body io.Reader) (Result, error) {
	var point struct {
		X *float64 `json:"x"`
		Y *float64 `json:"y"`
		R *float64 `json:"r"`
	}
	decoder := json.NewDecoder(body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&point); err != nil {
		return Result{}, fmt.Errorf("некорректный JSON: %w", err)
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		if err != nil {
			return Result{}, fmt.Errorf("некорректный JSON: %w", err)
		}
		return Result{}, errors.New("ожидается один JSON-объект")
	}
	if point.X == nil || point.Y == nil || point.R == nil {
		return Result{}, errors.New("поля x, y и r обязательны и должны быть числами")
	}
	return Result{X: *point.X, Y: *point.Y, R: *point.R}, nil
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
		writeAPIError(w, "отправьте точку с Content-Type: application/json", http.StatusUnsupportedMediaType)
		return
	}

	result, err := decodePoint(http.MaxBytesReader(w, r.Body, 4096))
	if err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			writeAPIError(w, "слишком большое тело запроса", http.StatusRequestEntityTooLarge)
		} else {
			writeAPIError(w, err.Error(), http.StatusBadRequest)
		}
		return
	}

	if err := result.validate(); err != nil {
		writeAPIError(w, err.Error(), http.StatusBadRequest)
		return
	}

	result.Area, err = currentArea(r.Context())
	if err != nil {
		log.Println("ошибка чтения версии области:", err)
		writeAPIError(w, "не удалось загрузить область", http.StatusInternalServerError)
		return
	}
	result.calculateHit()
	result.Timestamp = start.UnixMilli()
	result.ExecutionTimeMS = time.Since(start).Seconds() * 1000
	resultJSON, err := json.Marshal(result)
	if err != nil {
		writeAPIError(w, "не удалось сформировать результат", http.StatusInternalServerError)
		return
	}
	_, err = database.Exec(r.Context(), `
		INSERT INTO results (user_id, x, y, r, hit, timestamp, execution_time_ms, area_version_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`, user.ID, result.X, result.Y, result.R, result.Hit, result.Timestamp, result.ExecutionTimeMS, result.Area.ID)
	if err != nil {
		log.Println("ошибка сохранения результата:", err)
		writeAPIError(w, "не удалось сохранить результат", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(resultJSON); err != nil {
		log.Println("ошибка отправки ответа:", err)
		return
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
	rows, err := database.Query(r.Context(), `
		SELECT x, y, r, hit, timestamp, execution_time_ms,
		       area_versions.id, shift_x, shift_y, angle
		FROM results
		JOIN area_versions ON area_versions.id = results.area_version_id
		WHERE results.user_id = $1
		ORDER BY results.id
	`, user.ID)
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

	resultsJSON, err := json.Marshal(results)
	if err != nil {
		http.Error(w, "не удалось сформировать историю", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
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
		area, err := currentArea(r.Context())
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
