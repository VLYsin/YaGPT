package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
)

// Only fixed categories and numeric HTTP statuses are exposed. A provider can
// return arbitrary data in error.message/detail/param, including private input;
// do not relay it to UI, logs or diagnostic events.
type providerFailure struct {
	code, detail, stage, requestID string
	upstreamStatus, localStatus    int
}

func (e *providerFailure) Error() string { return e.code }
func (e *providerFailure) Unwrap() error { return errChatStream }
func failure(code, detail, stage string, localStatus int) *providerFailure {
	return &providerFailure{code: code, detail: detail, stage: stage, localStatus: localStatus}
}

var providerReqID = regexp.MustCompile(`^req_[0-9A-Za-z_-]{1,80}$`)

func (e *providerFailure) withHTTP(res *http.Response) *providerFailure {
	e.upstreamStatus = res.StatusCode
	if id := res.Header.Get("x-request-id"); providerReqID.MatchString(id) {
		e.requestID = id
	}
	return e
}
func (e *providerFailure) publicMessage() string {
	msg := e.detail
	switch e.stage {
	case "catalog":
		msg = "Каталог моделей: " + msg
	case "inference":
		msg = "Запрос к модели: " + msg
	case "stream":
		msg = "Поток ответа: " + msg
	case "auth":
		msg = "Авторизация: " + msg
	}
	if e.upstreamStatus != 0 {
		msg += fmt.Sprintf(" (HTTP провайдера %d)", e.upstreamStatus)
	}
	if e.requestID != "" {
		msg += ". ID запроса: " + e.requestID
	}
	return msg
}
func providerPublic(err error) (int, string, string) {
	var p *providerFailure
	if errors.As(err, &p) {
		return p.localStatus, p.code, p.publicMessage()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		p = failure("provider_timeout", "Истекло время ожидания. Попробуй позже.", "inference", 504)
		return p.localStatus, p.code, p.publicMessage()
	}
	return 502, "provider_failed", "Провайдер не завершил запрос. Проверь доступность модели и настройки."
}
func providerNetworkFailure(ctx context.Context, e error, stage string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var n net.Error
	if errors.Is(e, context.DeadlineExceeded) || (errors.As(e, &n) && n.Timeout()) {
		return failure("provider_timeout", "Истекло время ожидания. Попробуй позже.", stage, 504)
	}
	return failure("provider_network", "Не удалось установить соединение с провайдером. Проверь доступ сервера к интернету, DNS и маршрут.", stage, 502)
}

// Documented SIWC code allowlist; unrecognized codes are deliberately omitted.
func subscriptionCodeFailure(code, stage string) *providerFailure {
	switch code {
	case "subscription_sharing_user_not_eligible":
		return failure(code, "Использование подписки недоступно для выбранного аккаунта, пространства или политики. Проверь выбранный аккаунт и доступ к интеграции.", stage, 403)
	case "subscription_sharing_usage_limit_exceeded":
		return failure(code, "Достигнут лимит использования подписки для приложения. Проверь ChatGPT → Settings → Usage; не повторяй запрос сразу.", stage, 429)
	case "subscription_sharing_usage_unavailable":
		return failure(code, "Временно не удалось проверить доступный лимит подписки. Попробуй позже; вход сохранён.", stage, 503)
	case "subscription_sharing_unsupported_capability":
		return failure(code, "Запрошенная возможность или модель не поддерживается подпиской. Обнови каталог и выбери доступную модель.", stage, 400)
	case "subscription_sharing_route_not_supported":
		return failure(code, "Провайдер не разрешает этот маршрут для входа по подписке. Нужна проверка интеграции, а не новый вход.", stage, 403)
	case "subscription_sharing_invalid_user":
		return failure(code, "Не удалось подтвердить разрешение выбранного аккаунта. Проверь подключение ChatGPT и повтори вход только при подтверждённой потере авторизации.", stage, 401)
	case "chatpass_v2_scope_not_authorized", "chatpass_v2_invalid_authorization_context":
		return failure(code, "Предоставленные разрешения подписки не разрешают запрос. Проверь вход и согласия приложения.", stage, 403)
	case "subscription_sharing_user_unavailable":
		return failure(code, "Данные аккаунта временно недоступны. Попробуй позже; вход сохранён.", stage, 503)
	case "model_not_found":
		return failure("model_unavailable", "Модель недоступна для аккаунта. Обнови каталог моделей и выбери одну из доступных.", stage, 400)
	}
	return nil
}
func httpProviderFailure(res *http.Response, stage string) error {
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8192))
	var v struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(raw, &v)
	if p := subscriptionCodeFailure(v.Error.Code, stage); p != nil {
		return p.withHTTP(res)
	}
	var p *providerFailure
	switch res.StatusCode {
	case 401:
		p = failure("provider_auth_rejected", "Провайдер не принял авторизацию. Проверь выбранный аккаунт и разрешения.", stage, 401)
	case 403:
		p = failure("provider_permission_denied", "Доступ отклонён политикой, разрешениями или регионом обслуживания. Проверь регион и доступ к интеграции.", stage, 403)
	case 429:
		p = failure("provider_rate_limit", "Провайдер ограничил частоту или объём запросов. Попробуй позже.", stage, 429)
	case 503:
		p = failure("provider_unavailable", "Маршрут к провайдеру временно недоступен. Авторизация сохранена.", stage, 503)
	case 400:
		p = failure("provider_request_rejected", "Провайдер отклонил параметры запроса. Обнови каталог и проверь выбранную модель.", stage, 400)
	default:
		p = failure("provider_http_error", "Провайдер вернул ошибку HTTP.", stage, 502)
	}
	return p.withHTTP(res)
}
