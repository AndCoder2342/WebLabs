function canvas_scale(area, radius) {
    const shift = Math.max(Math.abs(area.shift_x), Math.abs(area.shift_y));
    const reach = (area.angle === 0 ? 1 : Math.SQRT2) * radius;
    const half_span = Math.max(1.5 * radius, shift + reach + 0.08 * radius);
    return Math.min(canvas.width, canvas.height) / 2 / half_span;
}

function draw(area, r) {
    const ctx = canvas.getContext('2d');

    const width = canvas.width;
    const height = canvas.height;
    const scale = canvas_scale(area, r);
    r *= scale;

    ctx.save();
    ctx.fillStyle = 'rgb(0 160 255)';
    ctx.strokeStyle = '#0077bf';
    ctx.lineWidth = 6;
    ctx.lineJoin = 'round';
    ctx.setLineDash([]);

    ctx.translate(width / 2 + area.shift_x * scale, height / 2 - area.shift_y * scale);
    ctx.rotate(-area.angle * Math.PI / 180);
    ctx.fillRect(0, -r, r, r);
    ctx.strokeRect(0, -r, r, r);

    ctx.beginPath();
    ctx.moveTo(-r / 2, 0);
    ctx.lineTo(0, 0);
    ctx.lineTo(0, -r);
    ctx.closePath();
    ctx.fill();
    ctx.stroke();

    ctx.beginPath();
    ctx.moveTo(0, 0);
    ctx.lineTo(r / 2, 0);
    ctx.arc(0, 0, r / 2, 0, Math.PI / 2);
    ctx.closePath();
    ctx.fill();
    ctx.stroke();
    ctx.restore();

    ctx.strokeStyle = 'black';
    ctx.lineWidth = 6;
    ctx.setLineDash([]);

    ctx.beginPath();
    ctx.moveTo(50, height / 2);
    ctx.lineTo(width - 50, height / 2);

    ctx.moveTo(width / 2, 50);
    ctx.lineTo(width / 2, height - 50);

    ctx.moveTo(width / 2, 50);
    ctx.lineTo(width / 2 - 20, 90);

    ctx.moveTo(width / 2, 50);
    ctx.lineTo(width / 2 + 20, 90);

    ctx.moveTo(width - 50, height / 2);
    ctx.lineTo(width - 90, height / 2 - 20);

    ctx.moveTo(width - 50, height / 2);
    ctx.lineTo(width - 90, height / 2 + 20);

    ctx.moveTo(width / 2 - 10, height / 2 - r);
    ctx.lineTo(width / 2 + 10, height / 2 - r);

    ctx.moveTo(width / 2 - 10, height / 2 - r / 2);
    ctx.lineTo(width / 2 + 10, height / 2 - r / 2);

    ctx.moveTo(width / 2 - 10, height / 2 + r / 2);
    ctx.lineTo(width / 2 + 10, height / 2 + r / 2);

    ctx.moveTo(width / 2 - 10, height / 2 + r);
    ctx.lineTo(width / 2 + 10, height / 2 + r);

    ctx.moveTo(width / 2 + r, height / 2 - 10);
    ctx.lineTo(width / 2 + r, height / 2 + 10);

    ctx.moveTo(width / 2 + r / 2, height / 2 - 10);
    ctx.lineTo(width / 2 + r / 2, height / 2 + 10);

    ctx.moveTo(width / 2 - r / 2, height / 2 - 10);
    ctx.lineTo(width / 2 - r / 2, height / 2 + 10);

    ctx.moveTo(width / 2 - r, height / 2 - 10);
    ctx.lineTo(width / 2 - r, height / 2 + 10);
    ctx.stroke();

    ctx.fillStyle = '#000';
    ctx.font = '60px Arial';

    ctx.fillText('R', width / 2 + 30, height / 2 - r);
    ctx.fillText('R/2', width / 2 + 30, height / 2 - r / 2);

    ctx.fillText('-R', width / 2 + 30, height / 2 + r);
    ctx.fillText('-R/2', width / 2 + 30, height / 2 + r / 2);

    ctx.fillText('R/2', width / 2 + r / 2, height / 2 - 30);
    ctx.fillText('R', width / 2 + r, height / 2 - 30);

    ctx.fillText('-R/2', width / 2 - r / 2, height / 2 - 30);
    ctx.fillText('-R', width / 2 - r, height / 2 - 30);

    ctx.fillText('x', width - 70, height / 2 - 40);
    ctx.fillText('y', width / 2 + 40, 90);

    ctx.fillText('x: ', 40, height - 100);
    ctx.fillText('y: ', 40, height - 40);
}

const Y_VALUES = [-2, -1.5, -1, -0.5, 0, 0.5, 1, 1.5, 2];
// const R_VALUES = [1, 1.5, 2, 2.5, 3];

class YSelect {
    constructor(container, values) {
        const label = document.createElement('label');
        label.htmlFor = 'y_input';
        label.textContent = 'Координата Y';

        this.select = document.createElement('select');
        this.select.id = 'y_input';
        this.select.name = 'y';
        Object.assign(this.select.style, {
            appearance: 'none',
            boxSizing: 'border-box',
            height: '40px',
            minHeight: '40px',
            maxHeight: '40px',
            flexShrink: '0'
        });

        const placeholder = document.createElement('option');
        placeholder.value = '';
        placeholder.textContent = 'Выберите Y';
        placeholder.disabled = true;
        placeholder.selected = true;
        this.select.appendChild(placeholder);

        for (const value of values) {
            const option = document.createElement('option');
            option.value = String(value);
            option.textContent = String(value);
            this.select.appendChild(option);
        }

        this.error = document.createElement('span');
        this.error.className = 'field-error';
        this.error.style.minHeight = '1.25em';
        this.error.style.lineHeight = '1.25';
        this.error.setAttribute('aria-live', 'polite');

        container.appendChild(label);
        container.appendChild(this.select);
        container.appendChild(this.error);
    }

    get value() {
        return this.select.value;
    }

    set value(value) {
        this.select.value = value;
    }

    addEventListener(type, listener) {
        this.select.addEventListener(type, listener);
    }

    setCustomValidity(message) {
        this.select.setCustomValidity(message);
        this.error.textContent = message;
    }
}

const canvas = document.getElementById('canvas');
const area_label = document.getElementById('area_label');
const show_current_area = document.getElementById('show_current_area');
const form = document.getElementById('form');
const x_input = document.getElementById('x_input');
const y_input = new YSelect(
    document.getElementById('y_component'),
    Y_VALUES
);
const form_error = document.getElementById('form_error');
const check_result = document.getElementById('check_result');
const batch_form = document.getElementById('batch_form');
const batch_file = document.getElementById('batch_file');
const batch_status = document.getElementById('batch_status');
const results_body = document.getElementById('results_body');
const table_container = results_body.closest('.table-container');
const r_inputs = document.querySelectorAll('input[name="r"]');

const sort_param = document.getElementById('sort_param');
const sort_option = document.getElementById('sort_option');
const history_hit = document.getElementById('history_hit');
const history_area = document.getElementById('history_area');
const history_from = document.getElementById('history_from');
const history_to = document.getElementById('history_to');
const history_error = document.getElementById('history_error');

const all_points = document.getElementById('show_all_points');
const sort_points_param = document.getElementById('sort_points_param');
const FORM_STORAGE_KEY = 'web_lab3_form';
const HISTORY_PAGE_SIZE = 50;

let next_history_page = 1;
let history_request = null;
let canvas_request = null;
let canvas_results = [];
let history_socket = null;
let reconnect_timer;
let current_area = {
    id: Number(canvas.dataset.areaId),
    shift_x: Number(canvas.dataset.shiftX),
    shift_y: Number(canvas.dataset.shiftY),
    angle: Number(canvas.dataset.angle)
};
let selected_result = null;
let last_checked_result = null;
let highlighted_result = null;
let canvas_position = null;
let canvas_hover = false;

async function read_server_error(response) {
    const content_type = response.headers.get('Content-Type') || '';
    if (content_type.startsWith('application/json')) {
        const {error} = await response.json();
        return error || 'Ошибка сервера: ' + response.status;
    }
    return (await response.text()).trim() || 'Ошибка сервера: ' + response.status;
}

function show_history_error(message) {
    history_error.textContent = message;
    history_error.hidden = message === '';
}

async function load_server_results(reset = false) {
    if (reset) {
        history_request?.abort();
        next_history_page = 1;
    } else if (history_request !== null || next_history_page === null) {
        return;
    }

    const request = new AbortController();
    history_request = request;
    const page = next_history_page;
    const query = new URLSearchParams({
        page: String(page),
        limit: String(HISTORY_PAGE_SIZE),
        sort: sort_param.value,
        order: sort_option.value === '>' ? 'asc' : 'desc'
    });
    if (history_area.value) query.set('area', history_area.value);
    if (history_hit.value) query.set('hit', history_hit.value);
    if (history_from.value) query.set('from', String(new Date(history_from.value).getTime()));
    if (history_to.value) query.set('to', String(new Date(history_to.value).getTime() + 59999));

    try {
        const response = await fetch('/api/results?' + query, {
            signal: request.signal
        });
        if (!response.ok) {
            throw new Error(await read_server_error(response));
        }

        const data = await response.json();
        if (request.signal.aborted) return;

        if (page === 1) {
            update_area_filter(data.versions ?? []);
            if (data.current_area.id >= current_area.id) {
                current_area = data.current_area;
            }
        }
        next_history_page = data.has_next ? page + 1 : null;
        show_history_error('');
        render_results(data.results, page === 1);
        if (page === 1) await load_canvas_results();
        requestAnimationFrame(load_more_history);
    } catch (error) {
        if (!request.signal.aborted) {
            show_history_error(error.message);
        }
    } finally {
        if (history_request === request) history_request = null;
    }
}

function load_more_history() {
    const remaining = table_container.scrollHeight - table_container.scrollTop - table_container.clientHeight;
    if (remaining <= 64) load_server_results();
}

function update_area_filter(versions) {
    const selected_version = history_area.value;
    history_area.length = 1;
    for (const version of versions) {
        history_area.add(new Option('Версия ' + version, String(version)));
    }
    if (versions.includes(Number(selected_version))) {
        history_area.value = selected_version;
    }
}

async function load_canvas_results() {
    canvas_request?.abort();
    if (!all_points.checked) {
        canvas_results = [];
        redraw_canvas();
        return;
    }

    const request = new AbortController();
    canvas_request = request;
    const query = new URLSearchParams({
        area: String(current_area.id),
        radius: get_selected_r()?.value ?? '1'
    });
    try {
        const response = await fetch('/api/results?' + query, {
            signal: request.signal
        });
        if (!response.ok) {
            throw new Error(await read_server_error(response));
        }
        const points = await response.json();
        if (request.signal.aborted) return;
        canvas_results = points;
        redraw_canvas();
    } catch (error) {
        if (!request.signal.aborted) {
            show_history_error(error.message);
        }
    }
}

function connect_history() {
    if (history_socket !== null) return;

    const protocol = location.protocol === 'https:' ? 'wss:' : 'ws:';
    const socket = new WebSocket(protocol + '//' + location.host + '/api/history/ws');
    history_socket = socket;
    socket.addEventListener('open', () => {
        clearTimeout(initial_history_timer);
        load_server_results(true);
    });
    socket.addEventListener('message', event => {
        if (event.data === 'history_changed') load_server_results(true);
    });
    socket.addEventListener('close', event => {
        if (history_socket !== socket) return;
        history_socket = null;
        if (event.code !== 1008) {
            reconnect_timer = setTimeout(connect_history, 2000);
        }
    });
}

function save_form_state() {
    const r_element = get_selected_r();

    const form_state = {
        x: x_input.value,
        y: y_input.value,
        r: r_element === null ? null : r_element.value
    };

    sessionStorage.setItem(
        FORM_STORAGE_KEY,
        JSON.stringify(form_state)
    );
}

function load_form_state() {
    const saved_state =
        sessionStorage.getItem(FORM_STORAGE_KEY);

    if (saved_state === null) {
        return;
    }

    try {
        const form_state =
            JSON.parse(saved_state);

        x_input.value = form_state.x || '';
        y_input.value = form_state.y || '';

        for (const checkbox of r_inputs) {
            checkbox.checked = checkbox.value === form_state.r;
        }
    } catch {
        sessionStorage.removeItem(
            FORM_STORAGE_KEY
        );
    }
}

function get_selected_r() {
    const selected = Array.from(r_inputs).filter(
        checkbox => checkbox.checked
    );

    if (selected.length !== 1) {
        return null;
    }

    return selected[0];
}

function select_r(event) {
    if (event.currentTarget.checked) {
        for (const checkbox of r_inputs) {
            if (checkbox !== event.currentTarget) {
                checkbox.checked = false;
            }
        }
    }

    save_form_state();
    redraw_canvas();
    load_canvas_results();
}

for (const checkbox of r_inputs) {
    checkbox.addEventListener('change', select_r);
}

x_input.addEventListener('input', validate_x);
x_input.addEventListener('input', redraw_canvas);
y_input.addEventListener('change', validate_y);
y_input.addEventListener('change', redraw_canvas);

function validate_x() {
    if (x_input.value !== '' && parse_x(x_input.value) === null) {
        x_input.setCustomValidity('X должен быть числом от −3 до 3');
    } else {
        x_input.setCustomValidity('');
    }
}

function validate_y() {
    if (y_input.value !== '' && parse_y(y_input.value) === null) {
        y_input.setCustomValidity('Выберите допустимое значение Y');
    } else {
        y_input.setCustomValidity('');
    }
}

function parse_number(value) {
    const normalized = value.trim().replace(',', '.');
    const number_pattern = /^[+-]?(?:\d+(?:\.\d+)?|\.\d+)$/;

    if (number_pattern.test(normalized) === false) {
        return null;
    }

    const number = Number(normalized);
    if (Number.isFinite(number) === false) {
        return null;
    }

    return number;
}

function parse_x(value) {
    const x = parse_number(value);

    if (x === null || x < -3 || x > 3) {
        return null;
    }

    return x;
}

function parse_y(value) {
    const y = parse_number(value);

    if (y === null || Y_VALUES.includes(y) === false) {
        return null;
    }

    return y;
}

function get_form_values() {
    const x = parse_x(x_input.value);

    if (x === null) {
        throw new Error('X должен быть числом от −3 до 3');
    }

    const y = parse_y(y_input.value);

    if (y === null) {
        throw new Error('Выберите координату Y');
    }

    const r_element = get_selected_r();

    if (r_element === null) {
        throw new Error('Выберите радиус R');
    }

    return {
        x: x,
        y: y,
        r: Number(r_element.value)
    };
}

function is_point_inside(x, y, r, area = current_area) {
    const angle = area.angle * Math.PI / 180;
    const cos = Math.cos(angle);
    const sin = Math.sin(angle);
    const dx = x - area.shift_x;
    const dy = y - area.shift_y;
    const u = cos * dx + sin * dy;
    const v = -sin * dx + cos * dy;
    const epsilon = 1e-10;

    const in_square = u >= -epsilon && u <= r + epsilon && v >= -epsilon && v <= r + epsilon;
    const in_triangle = u >= -r / 2 - epsilon && u <= epsilon && v >= -epsilon && v <= 2 * u + r + epsilon;
    const in_circle = u >= -epsilon && v <= epsilon && Math.hypot(u, v) <= r / 2 + epsilon;

    return in_square || in_triangle || in_circle;
}

function find_nearest_y(value) {
    let nearest = Y_VALUES[0];

    for (const allowed_y of Y_VALUES) {
        if (Math.abs(allowed_y - value) < Math.abs(nearest - value)) {
            nearest = allowed_y;
        }
    }

    return nearest;
}

function redraw_canvas() {
    const ctx = canvas.getContext('2d');
    const viewed_result = highlighted_result ?? selected_result;
    const r_element = get_selected_r();
    const r = viewed_result?.r ?? (r_element === null ? 1 : Number(r_element.value));
    const area = viewed_result?.area ?? current_area;
    const scale = canvas_scale(area, r);

    ctx.clearRect(0, 0, canvas.width, canvas.height);
    draw(area, r);
    show_current_area.hidden = selected_result === null;
    area_label.textContent = viewed_result === null
        ? 'Текущая версия области: ' + area.id
        : 'Область проверки: версия ' + area.id + ', R = ' + r;

    if (viewed_result !== null) {
        drawDots(viewed_result, scale, 7);
        return;
    }

    if (all_points.checked) {
        draw_all_points(sort_points_param.value, scale, r);
    }

    const saved_point_visible = last_checked_result?.area.id === area.id && last_checked_result.r === r;
    if (saved_point_visible) {
        drawDots(last_checked_result, scale);
    }

    let values = null;

    try {
        values = get_form_values();
    } catch {
        values = null;
    }

    if (values !== null && (!saved_point_visible ||
        values.x !== last_checked_result.x || values.y !== last_checked_result.y)) {
        values.hit = is_point_inside(
            values.x,
            values.y,
            values.r
        );

        drawDots(values, scale);
    }

    if (r_element !== null) {
        draw_target(scale);
    }
}

function drawDots(result, scale, radius = 5) {
    const ctx = canvas.getContext('2d');

    const width = canvas.width;
    const height = canvas.height;
    const point_x = width / 2 + result.x * scale;
    const point_y = height / 2 - result.y * scale;

    ctx.save();
    ctx.setLineDash([]);
    ctx.beginPath();
    ctx.arc(point_x, point_y, radius * Math.min(width, height) / 500, 0, Math.PI * 2);

    if (result.hit === true) {
        ctx.fillStyle = 'green';
    } else {
        ctx.fillStyle = 'red';
    }

    ctx.fill();
    ctx.strokeStyle = 'black';
    ctx.lineWidth = 4;
    ctx.stroke();
    ctx.restore();
}

async function canvas_click(event) {
    form_error.textContent = '';

    if (selected_result !== null || highlighted_result !== null) {
        form_error.textContent = 'Вернитесь к текущей области, чтобы проверить точку';
        return;
    }

    const width = canvas.width;
    const height = canvas.height;
    const position = canvas_coordinates(event);

    const r_element = get_selected_r();

    if (r_element === null) {
        form_error.textContent = 'Сначала выберите радиус R';
        return;
    }

    const r = Number(r_element.value);
    const scale = canvas_scale(current_area, r);

    let x = (position.x - width / 2) / scale;
    const raw_y = (height / 2 - position.y) / scale;

    x = Number(x.toFixed(2));
    const y = find_nearest_y(raw_y);

    if (Object.is(x, -0)) {
        x = 0;
    }

    if (parse_x(String(x)) === null) {
        form_error.textContent = 'X должен быть числом от −3 до 3';
        return;
    }

    x_input.value = String(x);
    y_input.value = String(y);
    validate_x();
    validate_y();
    save_form_state();
    redraw_canvas();

    try {
        await send_point_to_server({x: x, y: y, r: r});
    } catch (error) {
        form_error.textContent = error.message;
    }
}

function canvas_coordinates(event) {
    const rect = canvas.getBoundingClientRect();

    return {
        x: (event.clientX - rect.left - canvas.clientLeft) *
            canvas.width / (rect.width - 2 * canvas.clientLeft),
        y: (event.clientY - rect.top - canvas.clientTop) *
            canvas.height / (rect.height - 2 * canvas.clientTop)
    };
}

function canvas_target(event) {
    canvas_position = canvas_coordinates(event);
    canvas_hover = true;
    redraw_canvas();
}

function draw_target(scale) {
    if (canvas_position === null) {
        return;
    }

    const ctx = canvas.getContext('2d');
    const width = canvas.width;
    const height = canvas.height;
    const canvas_x = canvas_position.x;
    const canvas_y = canvas_position.y;

    const x = Number(
        ((canvas_x - width / 2) / scale).toFixed(2)
    );

    const y = Number(
        ((height / 2 - canvas_y) / scale).toFixed(2)
    );

    ctx.save();

    if (canvas_hover) {
        ctx.beginPath();
        ctx.setLineDash([30, 15]);
        ctx.moveTo(0, canvas_y);
        ctx.lineTo(canvas.width, canvas_y);
        ctx.moveTo(canvas_x, 0);
        ctx.lineTo(canvas_x, canvas.height);
        ctx.strokeStyle = 'black';
        ctx.lineWidth = 3;
        ctx.stroke();
    }

    ctx.fillStyle = '#000';
    ctx.font = '60px Arial';
    ctx.fillText(String(x), 110, height - 100);
    ctx.fillText(String(y), 110, height - 40);
    ctx.restore();
}

function format_date(timestamp) {
    return new Intl.DateTimeFormat('ru-RU', {
        dateStyle: 'medium',
        timeStyle: 'medium',
    }).format(new Date(timestamp));
}

function create_cell(value) {
    const cell = document.createElement('td');
    cell.textContent = String(value);
    return cell;
}

function draw_all_points(value, scale, r) {
    for (const result of canvas_results) {
        if (result.area.id !== current_area.id || result.r !== r) {
            continue;
        }
        if (value === 'in' && result.hit !== true) {
            continue;
        }

        if (value === 'out' && result.hit !== false) {
            continue;
        }

        drawDots(result, scale);
    }
}

function render_results(page_results, reset) {
    if (reset) {
        highlighted_result = null;
        results_body.replaceChildren();
        table_container.scrollTop = 0;
    }
    const rows = document.createDocumentFragment();

    for (const result of page_results) {
        const row = document.createElement('tr');

        row.addEventListener('mouseenter', () => {
            highlighted_result = result;
            redraw_canvas();
        });

        row.addEventListener('mouseleave', () => {
            highlighted_result = null;
            redraw_canvas();
        });

        let result_text;

        if (result.hit === true) {
            result_text = 'Попадание';
            row.className = 'hit';
        } else {
            result_text = 'Промах';
            row.className = 'miss';
        }
        const x_cell = create_cell(result.x);
        const y_cell = create_cell(result.y);
        const r_cell = create_cell(result.r);
        const result_cell = create_cell(result_text);
        const area_cell = document.createElement('td');
        const area_button = document.createElement('button');
        area_button.type = 'button';
        area_button.textContent = '№ ' + result.area.id;
        area_button.setAttribute('aria-label', 'Показать область проверки, версия ' + result.area.id);
        area_button.addEventListener('click', () => {
            selected_result = result;
            redraw_canvas();
        });
        area_cell.appendChild(area_button);
        const date_cell = create_cell(format_date(result.timestamp));
        const execution_cell = create_cell(result.execution_time_ms.toFixed(3));

        row.appendChild(x_cell);
        row.appendChild(y_cell);
        row.appendChild(r_cell);
        row.appendChild(result_cell);
        row.appendChild(area_cell);
        row.appendChild(date_cell);
        row.appendChild(execution_cell);

        rows.appendChild(row);
    }

    results_body.appendChild(rows);
    redraw_canvas();
}

async function button_send_form(event) {
    event.preventDefault();
    form_error.textContent = '';

    const submit_button = form.querySelector('button[type="submit"]');
    submit_button.disabled = true;

    try {
        if (parse_y(y_input.value) === null) {
            y_input.setCustomValidity('Выберите координату Y');
        }
        const values = get_form_values();
        await send_point_to_server(values);
    } catch (error) {
        form_error.textContent = error.message;
    } finally {
        submit_button.disabled = false;
    }
}

async function refresh_history_without_socket() {
    if (history_socket?.readyState !== WebSocket.OPEN) {
        await load_server_results(true);
    }
}

async function send_point_to_server(values) {
    const response = await fetch('/api/check', {
        method: 'POST',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify(values)
    });

    if (!response.ok) {
        throw new Error(await read_server_error(response));
    }

    const result = await response.json();
    last_checked_result = result;
    const outcome = result.hit ? 'Попадание' : 'Промах';
    check_result.textContent = `Последняя проверка: X = ${result.x}, Y = ${result.y}, R = ${result.r} — ${outcome}`;
    check_result.hidden = false;
    if (result.area.id > current_area.id) {
        current_area = result.area;
    }
    selected_result = null;
    redraw_canvas();
    await refresh_history_without_socket();
}

let batch_import = null;

async function button_send_batch(event) {
    event.preventDefault();

    const file = batch_file.files[0];
    const submit_button = batch_form.querySelector('button[type="submit"]');
    if (!file || submit_button.disabled) {
        return;
    }
    const current_import = batch_import ??= {
        key: crypto.getRandomValues(new Uint32Array(4)).join('-'),
        completed: false
    };
    submit_button.disabled = true;
    batch_file.disabled = true;
    batch_status.hidden = false;
    batch_status.textContent = 'Проверяем точки…';

    try {
        let points;
        try {
            points = JSON.parse(await file.text());
        } catch {
            throw new Error('Не удалось прочитать JSON-файл');
        }
        if (!Array.isArray(points)) {
            throw new Error('В файле должен быть JSON-массив точек');
        }

        const response = await fetch(batch_form.action, {
            method: 'POST',
            headers: {
                'Content-Type': 'application/json',
                'Idempotency-Key': current_import.key
            },
            body: JSON.stringify(points.map(point => ({x: point?.x, y: point?.y, r: point?.r})))
        });
        if (!response.ok) {
            throw new Error(await read_server_error(response));
        }

        const results = await response.json();
        batch_status.textContent = current_import.completed
            ? 'Этот пакет уже обработан. Проверено точек: ' + results.length
            : 'Проверено точек: ' + results.length;
        current_import.completed = true;
        await refresh_history_without_socket();
    } catch (error) {
        batch_status.textContent = error.message;
    } finally {
        batch_file.disabled = false;
        submit_button.disabled = false;
    }
}

form.addEventListener('submit', button_send_form);
batch_form.addEventListener('submit', button_send_batch);
batch_file.addEventListener('change', () => {
    batch_import = null;
    batch_status.hidden = true;
});

form.addEventListener('change', save_form_state);
x_input.addEventListener('input', save_form_state);

load_form_state();
validate_x();
validate_y();

for (const control of [sort_param, sort_option, history_hit, history_area, history_from, history_to]) {
    control.addEventListener('change', () => load_server_results(true));
}
table_container.addEventListener('scroll', load_more_history);

all_points.addEventListener('change', load_canvas_results);
sort_points_param.addEventListener('change', redraw_canvas);

show_current_area.addEventListener('click', () => {
    selected_result = null;
    highlighted_result = null;
    form_error.textContent = '';
    redraw_canvas();
});

redraw_canvas();

canvas.addEventListener('click', canvas_click);
canvas.addEventListener('mousemove', canvas_target);
canvas.addEventListener('mouseleave', () => {
    canvas_hover = false;
    redraw_canvas();
});

const initial_history_timer = setTimeout(() => load_server_results(true), 500);
connect_history();

window.addEventListener('pageshow', event => {
    if (event.persisted) connect_history();
});
window.addEventListener('pagehide', () => {
    clearTimeout(initial_history_timer);
    clearTimeout(reconnect_timer);
    const socket = history_socket;
    history_socket = null;
    socket?.close();
});

// docker compose up --build -d




// fetch('/api/check/batch', {
//     method: 'POST',
//     headers: {
//         'Content-Type': 'application/json',
//         'Idempotency-Key': 'limit-test-' + Date.now()
//     },
//     body: JSON.stringify(Array(501).fill({ x: 1, y: 0.5, r: 2 }))
// }).then(async response => console.log(response.status, await response.json()));