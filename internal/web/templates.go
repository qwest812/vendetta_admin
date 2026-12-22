package web

import (
	"bytes"
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"Vendetta_admin/internal/domain"
	"Vendetta_admin/internal/i18n"
	"Vendetta_admin/internal/supremacy"
)

//go:embed templates/*.gohtml
var templatesFS embed.FS

//go:embed static
var staticFS embed.FS

// funcsFor — функции шаблона для одного языка. Язык здесь замыкается,
// а не передаётся аргументом: наборов шаблонов у нас по одному на язык,
// поэтому в самих шаблонах достаточно {{t "ключ"}} — и внутри range,
// и внутри вложенных шаблонов, где «точка» уже не та.
func funcsFor(l i18n.Lang) template.FuncMap {
	return template.FuncMap{
		"t": l.T,
		// Картинки зданий и войск лежат у самой игры; адрес собирается
		// по имени, негодное имя даёт пустой адрес.
		"upgradeImg": supremacy.UpgradeImageURL,
		"unitImg":    supremacy.UnitImageURL,
		"lang":       func() i18n.Lang { return l },
		// otherLangs — что показать в переключателе: все языки, кроме
		// текущего. Их пока два, но пусть шаблон не знает и об этом.
		"otherLangs": func() []i18n.Lang { return otherLangs(l) },
		// Формат даты — часть перевода: русский и английский пишут её
		// по-разному, и подставлять один в оба было бы небрежностью.
		// speedmark — пометка скорости карты: обычная или во сколько раз быстрее.
		"speedmark": func(speed int) string {
			if speed <= 1 {
				return l.T("speed.normal")
			}
			return "⚡ x" + strconv.Itoa(speed)
		},
		"datetime": func(t time.Time) string { return t.Local().Format(l.T("format.datetime")) },
		// Дата без времени: в счёте по дням час ни к чему.
		"date": func(t time.Time) string { return t.Local().Format(l.T("format.date")) },
		// Число с разрядами: «75 245 863», как в газете. Целые разных типов приходят
		// из разных структур, поэтому приводим к int64 здесь.
		// Ширина полосы в процентах от самого большого в списке; самая
		// короткая не меньше 4%, иначе единица превращается в ничто.
		"barWidth": func(n, top int) int {
			if top <= 0 {
				return 0
			}
			return min(100, max(4, n*100/top))
		},
		// navActive — подсвечивать ли пункт меню: сам раздел и всё внутри
		// него («Игроки» — и в карточке игрока). Корень — только сам.
		"navActive": func(path, href string) bool {
			if href == "/" {
				return path == "/"
			}
			return path == href || strings.HasPrefix(path, href+"/")
		},
		// ago — «5 ч назад» от момента: для времени последней проверки.
		"ago": func(t time.Time) string { return agoText(l, time.Since(t)) },
		"grouped": func(v any) string {
			switch x := v.(type) {
			case int:
				return groupDigits(int64(x))
			case int64:
				return groupDigits(x)
			case float64:
				return groupDigits(int64(x))
			}
			return fmt.Sprint(v)
		},
		// День без года — подпись под столбиком графика, где год и так один.
		"day": func(t time.Time) string { return t.Local().Format(l.T("format.day")) },
		// Изменение со знаком: «+3», «−2», «0». Минус типографский — у
		// дефиса другая ширина, и столбец чисел пляшет.
		"signed": func(n int) string {
			switch {
			case n > 0:
				return "+" + strconv.Itoa(n)
			case n < 0:
				return "−" + strconv.Itoa(-n)
			}
			return "0"
		},
		// Высота столбика в процентах от самого высокого. Пустой день
		// остаётся без столбика, а не делится на ноль.
		"barPct": func(n, maxN int) int {
			if maxN <= 0 {
				return 0
			}
			return n * 100 / maxN
		},
		// Среднее за сутки с одним знаком: «0.4 в день» говорит больше, чем «0».
		// Редкие регистрации за длинный отрезок округлились бы до «0.0»,
		// будто их не было вовсе, — такие пишутся «<0.1».
		"perDay": func(n, days int) string {
			if n <= 0 || days <= 0 {
				return "0"
			}
			if v := float64(n) / float64(days); v >= 0.05 {
				return strconv.FormatFloat(v, 'f', 1, 64)
			}
			return "<0.1"
		},
		// Кд и опасность печатаются с двумя знаками: числа маленькие,
		// и разница между 1.2 и 1.25 в них существенна.
		"ratio": formatRatio,
		// Интервал воркера в интерфейсе читается словами: «45 мин» вместо «45m0s».
		"every": func(d time.Duration) string { return everyText(l, d) },
		// Разброс интервала пишется одной подписью — «45–50 мин», а не
		// «45 мин – 50 мин»: единица у обеих границ одна и та же.
		// Равные границы означают ровный интервал, и тире там ни к чему.
		"everySpan": func(from, to time.Duration) string {
			if to <= from {
				return everyText(l, from)
			}
			if fh, th := int(from.Hours()), int(to.Hours()); fh > 0 && from%time.Hour == 0 && to%time.Hour == 0 {
				return l.T("unit.hours.span", fh, th)
			}
			return l.T("unit.minutes.span", int(from.Minutes()), int(to.Minutes()))
		},
		// Роль, статус клана и уровень шкалы приходят из domain кодами:
		// подпись к коду — дело языка, а не предметной области.
		"role": func(r domain.Role) string { return l.T(r.TitleKey()) },
		"plan": func(p domain.Plan) string { return l.T(p.TitleKey()) },
		// plans — все пакеты по возрастанию: выбор в «Доступах» перечисляет
		// их сам, чтобы новый пакет не пришлось дописывать ещё и в шаблон.
		"plans": func() []domain.Plan { return domain.Plans },
		// minSubnets — с какого числа подсетей вход стоит внимания. Порог —
		// решение предметной области, и шаблон его спрашивает, а не
		// повторяет числом: разъехались бы они молча.
		"minSubnets": func() int { return domain.SharedLoginSubnets },
		"clanStatus": func(c domain.ClanStatus) string { return l.T(c.TitleKey()) },
		// Список имён в одну строку: подсказка «кто отметил» показывается
		// атрибутом title, а он строку и ждёт.
		"join": func(items []string) string { return strings.Join(items, ", ") },
		// list — короткий список строк прямо в шаблоне: перебрать
		// пункты переключателя, не заводя под них данных в обработчике.
		"list": func(items ...string) []string { return items },
		"dict": func(values ...any) (map[string]any, error) {
			if len(values)%2 != 0 {
				return nil, fmt.Errorf("dict: нечётное число аргументов")
			}
			m := make(map[string]any, len(values)/2)
			for i := 0; i < len(values); i += 2 {
				key, ok := values[i].(string)
				if !ok {
					return nil, fmt.Errorf("dict: ключ должен быть строкой")
				}
				m[key] = values[i+1]
			}
			return m, nil
		},
	}
}

// pages — по одному дереву шаблонов на страницу: каждая страница
// подмешивается к общему каркасу base.gohtml.
type pages map[string]*template.Template

// site — шаблоны всех страниц на всех языках. Разбор один и тот же, разные
// только функции: дешевле держать по набору на язык, чем таскать язык через
// каждую «точку» в шаблонах.
type site map[i18n.Lang]pages

func parseSite() (site, error) {
	out := site{}
	for _, l := range i18n.All {
		p, err := parseTemplates(l)
		if err != nil {
			return nil, fmt.Errorf("язык %s: %w", l, err)
		}
		out[l] = p
	}
	return out, nil
}

func parseTemplates(l i18n.Lang) (pages, error) {
	names, err := fs.Glob(templatesFS, "templates/*.gohtml")
	if err != nil {
		return nil, err
	}

	out := pages{}
	for _, name := range names {
		base := strings.TrimSuffix(name[len("templates/"):], ".gohtml")
		if base == "base" || strings.HasPrefix(base, "_") {
			continue
		}
		files := []string{"templates/base.gohtml", name}
		if partials, _ := fs.Glob(templatesFS, "templates/_*.gohtml"); len(partials) > 0 {
			files = append(files, partials...)
		}
		tmpl, err := template.New("base.gohtml").Funcs(funcsFor(l)).ParseFS(templatesFS, files...)
		if err != nil {
			return nil, fmt.Errorf("шаблон %s: %w", name, err)
		}
		out[base] = tmpl
	}
	return out, nil
}

// everyText — интервал словами: «45 мин», «2 ч». Час пишется часом только
// когда он целый, иначе счёт идёт в минутах.
func everyText(l i18n.Lang, d time.Duration) string {
	if h := int(d.Hours()); h > 0 && d%time.Hour == 0 {
		return l.T("unit.hours", h)
	}
	return l.T("unit.minutes", int(d.Minutes()))
}

// render буферизует вывод, чтобы ошибка шаблона не отдавалась
// пользователю посреди наполовину сформированной страницы.
func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, page string, data map[string]any) {
	lang := langOf(r)
	tmpl, ok := s.pages[lang][page]
	if !ok {
		s.serverError(w, r, fmt.Errorf("нет шаблона %q", page))
		return
	}
	if data == nil {
		data = map[string]any{}
	}
	data["CurrentUser"] = currentUser(r)
	data["CSRFToken"] = csrfToken(r)
	data["Path"] = r.URL.Path
	data["FeedbackBadge"] = s.feedbackBadge(r)
	data["Lang"] = lang
	// Manual — открыты ли ручные разделы. Нужен меню на каждой странице,
	// поэтому кладётся здесь, а не каждым обработчиком.
	data["Manual"] = s.manualOn(r.Context())
	// Back — куда вернуться после переключения языка: на ту же страницу
	// со всеми её параметрами, а не на главную.
	data["Back"] = backTo(r.URL)

	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, "base.gohtml", data); err != nil {
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

// renderPartial отдаёт один блок шаблона — для ответов HTMX.
func (s *Server) renderPartial(w http.ResponseWriter, r *http.Request, page, block string, data map[string]any) {
	s.renderPartialStatus(w, r, http.StatusOK, page, block, data)
}

// renderPartialStatus — тот же блок, но со своим кодом ответа. Нужен там,
// где htmx отдаёт не «получилось», а «так нельзя»: код должен остаться
// честным, а разметка всё равно приезжает — в ней и написано, что не так.
func (s *Server) renderPartialStatus(w http.ResponseWriter, r *http.Request, status int,
	page, block string, data map[string]any) {

	tmpl, ok := s.pages[langOf(r)][page]
	if !ok {
		s.serverError(w, r, fmt.Errorf("нет шаблона %q", page))
		return
	}
	if data == nil {
		data = map[string]any{}
	}
	data["CurrentUser"] = currentUser(r)
	data["CSRFToken"] = csrfToken(r)
	data["Lang"] = langOf(r)
	data["Manual"] = s.manualOn(r.Context())

	var buf bytes.Buffer
	if err := tmpl.ExecuteTemplate(&buf, block, data); err != nil {
		s.serverError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}

// feedbackBadge — число рядом с разделом обратной связи в шапке. Считается
// на каждой странице: пометка «вам ответили» бесполезна, если её видно только
// в самом разделе. Ошибку показывать некому и незачем — шапка не то место,
// где сообщают о сбое базы, поэтому она просто уходит в лог.
func (s *Server) feedbackBadge(r *http.Request) int {
	me := currentUser(r)
	if me == nil || s.feedback == nil {
		return 0
	}
	n, err := s.feedback.Badge(r.Context(), me)
	if err != nil {
		s.log.Error("не посчитаны обращения", "err", err, "user_id", me.ID)
		return 0
	}
	return n
}

func csrfToken(r *http.Request) string {
	if sess := currentSession(r); sess != nil {
		return sess.CSRFToken
	}
	return ""
}

// backTo — адрес страницы для переключателя языка. Параметры сохраняем: без
// них человек вернулся бы к пустому поиску. Кроме state: он означает «сходи
// в партию за состоянием», и в чужой партии это проверка карты, а в своей —
// настоящий вход в игру. Смена языка ни того, ни другого стоить не должна.
func backTo(u *url.URL) string {
	if !u.Query().Has("state") {
		return u.RequestURI()
	}
	back := *u
	q := back.Query()
	q.Del("state")
	back.RawQuery = q.Encode()
	return back.RequestURI()
}
