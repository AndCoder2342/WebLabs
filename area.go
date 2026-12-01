package main

import (
	"context"
	"errors"
	"log"
	"math"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"
)

type AreaVersion struct {
	ID     int64   `json:"id"`
	ShiftX float64 `json:"shift_x"`
	ShiftY float64 `json:"shift_y"`
	Angle  float64 `json:"angle"`
}

type AreaDraft struct {
	ShiftX  float64
	ShiftY  float64
	Angle   float64
	Version int64
}

type AreaPage struct {
	Draft AreaDraft
	Saved string
	Error string
}

type areaReader interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func currentArea(ctx context.Context, reader areaReader) (AreaVersion, error) {
	var area AreaVersion
	err := reader.QueryRow(ctx, `
		SELECT id, shift_x, shift_y, angle
		FROM area_versions ORDER BY id DESC LIMIT 1
	`).Scan(&area.ID, &area.ShiftX, &area.ShiftY, &area.Angle)
	return area, err
}

func (app *application) renderAreaPage(w http.ResponseWriter, r *http.Request, status int, message string) {
	var page AreaPage
	page.Error = message
	switch r.URL.Query().Get("saved") {
	case "draft":
		page.Saved = "Черновик сохранён"
	case "published":
		page.Saved = "Новая версия области опубликована"
	}
	draft := &page.Draft
	err := app.database.QueryRow(r.Context(), `
		SELECT shift_x, shift_y, angle, version FROM area_drafts WHERE id = 1
	`).Scan(&draft.ShiftX, &draft.ShiftY, &draft.Angle, &draft.Version)
	if err != nil {
		log.Println("ошибка чтения черновика:", err)
		http.Error(w, "не удалось загрузить черновик", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	app.renderTemplate(w, "area.html", page)
}

func (app *application) areaHandler(w http.ResponseWriter, r *http.Request) {
	user, ok := app.requireUser(w, r)
	if !ok {
		return
	}
	if !user.IsAdmin {
		http.Error(w, "требуются права администратора", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodPost {
		app.renderAreaPage(w, r, http.StatusOK, "")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		app.renderAreaPage(w, r, http.StatusBadRequest, "Не удалось прочитать форму")
		return
	}
	version, err := strconv.ParseInt(r.PostForm.Get("version"), 10, 64)
	if err != nil || version < 1 {
		app.renderAreaPage(w, r, http.StatusBadRequest, "Неверная версия черновика")
		return
	}
	shiftX, xErr := readNumber(r, "shift_x")
	shiftY, yErr := readNumber(r, "shift_y")
	angle, angleErr := readNumber(r, "angle")
	if xErr != nil || yErr != nil || angleErr != nil ||
		math.IsNaN(shiftX) || math.IsNaN(shiftY) || math.IsNaN(angle) ||
		math.IsInf(shiftX, 0) || math.IsInf(shiftY, 0) || math.IsInf(angle, 0) {
		app.renderAreaPage(w, r, http.StatusBadRequest, "Введите конечные числа для сдвига и угла")
		return
	}
	draft := AreaDraft{
		ShiftX:  shiftX,
		ShiftY:  shiftY,
		Angle:   math.Mod(angle, 360),
		Version: version,
	}
	action := r.PostForm.Get("action")
	var redirect string
	switch action {
	case "save":
		redirect = "/admin/area?saved=draft"
	case "publish":
		redirect = "/admin/area?saved=published"
	default:
		app.renderAreaPage(w, r, http.StatusBadRequest, "Неизвестное действие")
		return
	}

	err = app.saveArea(r.Context(), draft, action == "publish")
	if errors.Is(err, pgx.ErrNoRows) {
		app.renderAreaPage(w, r, http.StatusConflict, "Черновик изменился в другой вкладке. Ниже загружена актуальная редакция.")
		return
	}
	if err != nil {
		log.Println("ошибка сохранения области:", err)
		http.Error(w, "не удалось сохранить область", http.StatusInternalServerError)
		return
	}
	http.Redirect(w, r, redirect, http.StatusSeeOther)
}

func (app *application) saveArea(ctx context.Context, draft AreaDraft, publish bool) error {
	const update = `
		UPDATE area_drafts
		SET shift_x = $1, shift_y = $2, angle = $3, version = version + 1
		WHERE id = 1 AND version = $4
	`
	query := update + " RETURNING version"
	if publish {
		query = `WITH draft AS (` + update + ` RETURNING shift_x, shift_y, angle)
			INSERT INTO area_versions (shift_x, shift_y, angle)
			SELECT shift_x, shift_y, angle FROM draft RETURNING id`
	}

	var id int64
	return app.database.QueryRow(ctx, query, draft.ShiftX, draft.ShiftY, draft.Angle, draft.Version).Scan(&id)
}
