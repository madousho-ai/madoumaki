//go:build integration

package auth_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"testing"
	"time"

	"github.com/go-telegram/bot/models"

	"github.com/madousho-ai/madoumaki/internal/testutil"
	"github.com/madousho-ai/madoumaki/internal/testutil/faketg"
)

const (
	waitTimeout = 10 * time.Second
	lang        = "en"
	chromeUA    = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

	textSuccessPrefix   = "✅ Logged in. Go back to the browser where you started the login; the page will open the admin panel automatically.\n"
	textWrongDigits     = "❌ The number does not match, login cancelled. If you did not start this login, you can ignore this message."
	textNotMe           = "🚫 Login cancelled."
	textCancelledByOthr = "Login cancelled: this login link was opened by another Telegram account."
	textInvalidatedOthr = "This login request is no longer valid. Please go back to the web page and start again."
	textLoggedOutAll    = "✅ Logged out of all web sessions. Every browser will need to log in again."
	emptyKeyboard       = `{"inline_keyboard":[]}`
)

type loginRequest struct {
	DeepLink  string    `json:"deep_link"`
	Digits    int       `json:"digits"`
	ExpiresAt time.Time `json:"expires_at"`
}

func (l loginRequest) token(t *testing.T) string {
	t.Helper()
	u, err := url.Parse(l.DeepLink)
	if err != nil {
		t.Fatalf("parse deep_link %q: %v", l.DeepLink, err)
	}
	return u.Query().Get("start")
}

// raw sends a body-less request through c's cookie jar with exactly the headers in hdr; unlike
// Client.Do it adds no Origin, so a test can send none or a foreign one.
func raw(t *testing.T, c *testutil.Client, method, path string, hdr map[string]string) *testutil.Resp {
	t.Helper()
	req, err := http.NewRequestWithContext(context.Background(), method, c.BaseURL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return &testutil.Resp{Method: method, Path: path, Status: resp.StatusCode, Reason: resp.Header.Get("X-Madoumaki-Reason"), Header: resp.Header, Body: body}
}

func createLogin(t *testing.T, c *testutil.Client) (loginRequest, *testutil.Resp) {
	t.Helper()
	r := raw(t, c, http.MethodPost, "/api/auth/login-requests", map[string]string{"User-Agent": chromeUA, "Origin": c.BaseURL})
	r.MustStatus(t, http.StatusCreated)
	var lr loginRequest
	r.JSON(t, &lr)
	return lr, r
}

func poll(t *testing.T, c *testutil.Client) (string, *testutil.Resp) {
	t.Helper()
	r := c.Post(t, "/api/auth/login-requests/current/poll", nil).MustStatus(t, http.StatusOK)
	var out struct {
		Status string `json:"status"`
	}
	r.JSON(t, &out)
	return out.Status, r
}

func cookie(r *testutil.Resp, name string) *http.Cookie {
	for _, c := range (&http.Response{Header: r.Header}).Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// nextCall waits for the call of method that follows the n already recorded.
func nextCall(t *testing.T, tg *faketg.Server, method string, n int) faketg.Call {
	t.Helper()
	calls := tg.WaitFor(method, n+1, waitTimeout)
	if len(calls) <= n {
		t.Fatalf("no %s after the %d existing calls", method, n)
	}
	return calls[n]
}

// barrier makes sure every update already sent from user's private chat was fully handled: the bot
// handles one private chat's updates in order, so once /start without a token is answered, the
// earlier ones are done (e.g. the login message id is stored).
func barrier(t *testing.T, env *testutil.AppEnv, user int64) {
	t.Helper()
	n := len(env.TG.Calls("sendMessage"))
	env.TG.PushMessage(models.ChatTypePrivate, user, lang, "/start")
	nextCall(t, env.TG, "sendMessage", n)
}

// openLink sends /start <token> privately from user and returns the bot's reply.
func openLink(t *testing.T, env *testutil.AppEnv, user int64, token string) faketg.Call {
	t.Helper()
	n := len(env.TG.Calls("sendMessage"))
	env.TG.PushMessage(models.ChatTypePrivate, user, lang, "/start "+token)
	msg := nextCall(t, env.TG, "sendMessage", n)
	barrier(t, env, user)
	return msg
}

func keyboard(t *testing.T, c faketg.Call) [][]models.InlineKeyboardButton {
	t.Helper()
	var kb models.InlineKeyboardMarkup
	if err := json.Unmarshal([]byte(c.Params["reply_markup"]), &kb); err != nil {
		t.Fatalf("decode reply_markup %q: %v", c.Params["reply_markup"], err)
	}
	return kb.InlineKeyboard
}

func twoDigits(n int) string { return string([]byte{byte('0' + n/10), byte('0' + n%10)}) }

// digitButtons returns the callback data of the digit button showing digits and of one that does not.
func digitButtons(t *testing.T, c faketg.Call, digits int) (right, wrong string) {
	t.Helper()
	for _, b := range keyboard(t, c)[0] {
		if b.Text == twoDigits(digits) {
			right = b.CallbackData
		} else {
			wrong = b.CallbackData
		}
	}
	if right == "" || wrong == "" {
		t.Fatalf("keyboard %s lacks a right or a wrong button for %d", c.Params["reply_markup"], digits)
	}
	return right, wrong
}

// press clicks a button and waits until the whole callback was handled.
func press(t *testing.T, env *testutil.AppEnv, user int64, msgID int, data string) {
	t.Helper()
	env.TG.PushCallback(user, msgID, data)
	barrier(t, env, user)
}

// login runs the deep-link flow for user in browser c and returns the session cookie value.
func login(t *testing.T, env *testutil.AppEnv, c *testutil.Client, user int64) string {
	t.Helper()
	lr, _ := createLogin(t, c)
	msg := openLink(t, env, user, lr.token(t))
	right, _ := digitButtons(t, msg, lr.Digits)
	press(t, env, user, msg.MessageID, right)
	status, r := poll(t, c)
	ck := cookie(r, "mdm_session")
	if status != "confirmed" || ck == nil {
		t.Fatalf("poll after confirm: status %q, mdm_session %v", status, ck)
	}
	c.TelegramID = user
	return ck.Value
}

type me struct {
	TelegramID  int64  `json:"telegram_id"`
	DisplayName string `json:"display_name"`
	IsRoot      bool   `json:"is_root"`
	Scope       string `json:"scope"`
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
