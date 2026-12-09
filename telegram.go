package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var reFailTag = regexp.MustCompile(`#fail:([a-f0-9]{20})`)

func (a *App) bg(fn func(ctx context.Context)) {
	go func() {
		defer func() {
			if e := recover(); e != nil {
				logf("background task panic: %v", e)
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		fn(ctx)
	}()
}

func (a *App) tgCall(ctx context.Context, method string, payload any) (json.RawMessage, error) {
	tok := a.sStr("telegram", "botToken")
	if tok == "" {
		return nil, errors.New("telegram bot token is not set")
	}
	b, _ := json.Marshal(payload)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", a.cfg.TelegramBase+"/bot"+tok+"/"+method, bytes.NewReader(b))
	if err != nil {
		return nil, errors.New("telegram request failed")
	}
	req.Header.Set("Content-Type", "application/json")
	return a.tgDo(req)
}

func (a *App) tgDo(req *http.Request) (json.RawMessage, error) {
	resp, err := a.hc.Do(req)
	if err != nil {
		return nil, errors.New("telegram unreachable")
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var out struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
		Desc   string          `json:"description"`
	}
	if json.Unmarshal(data, &out) != nil || !out.OK {
		return nil, fmt.Errorf("telegram: %s", clip(out.Desc, 120))
	}
	return out.Result, nil
}

func (a *App) tgSendText(ctx context.Context, chat, text string, markup any) {
	if chat == "" || a.sStr("telegram", "botToken") == "" {
		return
	}
	p := Obj{"chat_id": chat, "text": text, "disable_web_page_preview": true}
	if markup != nil {
		p["reply_markup"] = markup
	}
	if _, err := a.tgCall(ctx, "sendMessage", p); err != nil {
		logf("telegram sendMessage: %v", err)
	}
}

func (a *App) tgSendPhoto(ctx context.Context, chat string, photo []byte, caption string, markup any) {
	tok := a.sStr("telegram", "botToken")
	if chat == "" || tok == "" {
		return
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("chat_id", chat)
	_ = mw.WriteField("caption", clip(caption, 1000))
	if markup != nil {
		mj, _ := json.Marshal(markup)
		_ = mw.WriteField("reply_markup", string(mj))
	}
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", `form-data; name="photo"; filename="payment.jpg"`)
	h.Set("Content-Type", "image/jpeg")
	if part, err := mw.CreatePart(h); err == nil {
		_, _ = part.Write(photo)
	}
	_ = mw.Close()
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", a.cfg.TelegramBase+"/bot"+tok+"/sendPhoto", &buf)
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if _, err := a.tgDo(req); err != nil {
		logf("telegram sendPhoto: %v", err)
	}
}

func orderButtons(oid string) Obj {
	return Obj{"inline_keyboard": []any{[]any{
		Obj{"text": "✅ Approve", "callback_data": "ap:" + oid},
		Obj{"text": "❌ Fail", "callback_data": "fl:" + oid},
	}}}
}

func (a *App) providerChat(o *Order) string {
	if o.Chat != "" {
		return o.Chat
	}
	return a.sStr("telegram", "upiChatId")
}

func (a *App) orderText(o *Order, owner bool) string {
	t := fmt.Sprintf("Order #%s\nPlan: %s\nAmount: ₹%d for %d credits\nUPI: %s", o.ID, o.PlanName, o.Amount, o.Credits, o.UPI)
	if owner {
		t += fmt.Sprintf("\nDevice: %s\nIP: %s", o.Dev, o.IP)
	}
	return t
}

// notifyOrder tells the owner and the UPI provider. Only the owner sees device id and IP.
func (a *App) notifyOrder(o Order, header string, photo []byte) {
	a.bg(func(ctx context.Context) {
		owner, prov := a.sStr("telegram", "ownerChatId"), a.providerChat(&o)
		send := func(chat string, isOwner bool) {
			text := header + "\n" + a.orderText(&o, isOwner)
			if photo != nil {
				a.tgSendPhoto(ctx, chat, photo, text, orderButtons(o.ID))
			} else {
				a.tgSendText(ctx, chat, text, nil)
			}
		}
		send(owner, true)
		if prov != "" && prov != owner {
			send(prov, false)
		}
	})
}

type tgChat struct {
	ID int64 `json:"id"`
}

type tgUpdate struct {
	CallbackQuery *struct {
		ID      string `json:"id"`
		Data    string `json:"data"`
		Message *struct {
			MessageID int    `json:"message_id"`
			Chat      tgChat `json:"chat"`
		} `json:"message"`
	} `json:"callback_query"`
	Message *struct {
		Chat    tgChat `json:"chat"`
		Text    string `json:"text"`
		ReplyTo *struct {
			Text string `json:"text"`
		} `json:"reply_to_message"`
	} `json:"message"`
}

func (a *App) tgAllowed(chat string, o *Order) bool {
	if chat == "" {
		return false
	}
	return chat == a.sStr("telegram", "ownerChatId") || chat == a.providerChat(o)
}

func (a *App) hTelegram(w http.ResponseWriter, r *http.Request) {
	secret := a.sStr("telegram", "webhookSecret")
	if secret == "" || !ctEq(r.PathValue("secret"), secret) || !ctEq(r.Header.Get("X-Telegram-Bot-Api-Secret-Token"), secret) {
		http.NotFound(w, r)
		return
	}
	var up tgUpdate
	if !readJSON(w, r, 1<<20, &up) {
		return
	}
	w.WriteHeader(200)
	a.bg(func(ctx context.Context) { a.handleTG(ctx, &up) })
}

func (a *App) handleTG(ctx context.Context, up *tgUpdate) {
	if cq := up.CallbackQuery; cq != nil && cq.Message != nil {
		chat := strconv.FormatInt(cq.Message.Chat.ID, 10)
		act, oid, _ := strings.Cut(cq.Data, ":")
		ord, ok := a.loadOrder(ctx, oid)
		answer := func(t string) { _, _ = a.tgCall(ctx, "answerCallbackQuery", Obj{"callback_query_id": cq.ID, "text": t}) }
		if !ok || !a.tgAllowed(chat, ord) {
			answer("Not allowed")
			return
		}
		switch act {
		case "ap":
			if _, err := a.decideOrder(ctx, oid, true, "telegram:"+chat, ""); err != nil {
				answer(clip(err.Error(), 150))
				return
			}
			answer("Approved. Credits added.")
			_, _ = a.tgCall(ctx, "editMessageReplyMarkup", Obj{"chat_id": chat, "message_id": cq.Message.MessageID, "reply_markup": Obj{"inline_keyboard": []any{}}})
			a.tgSendText(ctx, chat, "✅ Order #"+oid+" approved.", nil)
		case "fl":
			answer("Send the reason as a reply")
			a.tgSendText(ctx, chat, "Reply to this message with the reason for failing order #"+oid+"\n#fail:"+oid, Obj{"force_reply": true, "selective": true})
		}
		return
	}
	if m := up.Message; m != nil && m.ReplyTo != nil && strings.TrimSpace(m.Text) != "" {
		tag := reFailTag.FindStringSubmatch(m.ReplyTo.Text)
		if tag == nil {
			return
		}
		chat := strconv.FormatInt(m.Chat.ID, 10)
		ord, ok := a.loadOrder(ctx, tag[1])
		if !ok || !a.tgAllowed(chat, ord) {
			return
		}
		if _, err := a.decideOrder(ctx, tag[1], false, "telegram:"+chat, clip(m.Text, 200)); err != nil {
			a.tgSendText(ctx, chat, "Could not fail the order: "+clip(err.Error(), 120), nil)
			return
		}
		a.tgSendText(ctx, chat, "❌ Order #"+tag[1]+" marked failed.", nil)
	}
}

// hTGWebhook (owner): registers the webhook with Telegram.
func (a *App) hTGWebhook(w http.ResponseWriter, r *http.Request, s *Sess) {
	secret := a.sStr("telegram", "webhookSecret")
	if secret == "" {
		secret = randHex(16)
		if err := a.setSecret(r.Context(), "telegram", "webhookSecret", secret); err != nil {
			jsonErr(w, 500, "could not save webhook secret")
			return
		}
	}
	hook := a.publicBase(r) + "/tg/" + secret
	if a.cfg.APIHost != "" {
		hook = "https://" + a.cfg.APIHost + "/tg/" + secret
	}
	_, err := a.tgCall(r.Context(), "setWebhook", Obj{"url": hook, "secret_token": secret, "allowed_updates": []string{"message", "callback_query"}})
	if err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	a.audit(r, s, "telegram_webhook", "", "")
	writeJSON(w, 200, Obj{"ok": true})
}

func (a *App) hTGTest(w http.ResponseWriter, r *http.Request, s *Sess) {
	chat := a.sStr("telegram", "ownerChatId")
	if chat == "" {
		jsonErr(w, 400, "set the owner chat id first")
		return
	}
	if _, err := a.tgCall(r.Context(), "sendMessage", Obj{"chat_id": chat, "text": "Kantaap test message: the bot is connected."}); err != nil {
		jsonErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, Obj{"ok": true})
}
