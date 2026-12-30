package alerts

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"nettoolbox/internal/driver"
	"nettoolbox/internal/drivers/netx"
	"nettoolbox/internal/inventory"
	"nettoolbox/internal/model"
)

// Channel is one way to tell people. Secrets are sealed and never leave the backend.
type Channel struct {
	ID       string            `json:"id"`
	Type     string            `json:"type"`
	Name     string            `json:"name"`
	On       bool              `json:"on"`
	Recovery bool              `json:"recovery"`        // also tell when a trouble is over
	Faults   bool              `json:"faults"`          // only devices that are not there
	Sites    []string          `json:"sites,omitempty"` // only these and the groups; both empty: all
	Groups   []inventory.Group `json:"groups,omitempty"`
	Tags     []string          `json:"tags,omitempty"`
	Config   map[string]string `json:"config,omitempty"`
	Secrets  map[string]string `json:"secrets,omitempty"`
}

func (c Channel) wants(a *Alert, d inventory.Device) bool {
	if c.Faults && a.Level != model.LevelFault {
		return false
	}
	if len(c.Sites)+len(c.Groups) > 0 && !d.At(c.Sites, c.Groups) {
		return false
	}
	return len(c.Tags) == 0 || slices.ContainsFunc(c.Tags, func(t string) bool {
		return slices.ContainsFunc(d.Tags, func(o string) bool { return strings.EqualFold(o, t) })
	})
}

// ChannelType describes the form of a channel, the way a driver describes a device's.
type ChannelType struct {
	ID     string         `json:"id"`
	Name   string         `json:"name"`
	Help   string         `json:"help,omitempty"`
	Fields []driver.Field `json:"fields"`
	send   func(ctx context.Context, c conf, m message) error
}

type conf map[string]string // settings and opened secrets

// TypeDesktop is the computer the desktop app runs on; only that app offers it.
const TypeDesktop = "desktop"

var channelTypes = []ChannelType{
	{ID: "telegram", Name: "Telegram", Help: "Make a bot with @BotFather and write it a message, or add it to a group. Leave the chat empty and press Send test: the answer lists the chats the bot has seen.",
		Fields: []driver.Field{
			{Key: "token", Label: "Bot token", Type: "password", Secret: true, Required: true},
			{Key: "chat", Label: "Chat", Type: "text", Help: "A number, or @name of a channel"},
			{Key: "thread", Label: "Topic", Type: "text", Help: "Number of a topic in a group with topics; usually empty"},
			{Key: "server", Label: "API address", Type: "text", Default: "https://api.telegram.org", Required: true},
		}, send: sendTelegram},
	{ID: "email", Name: "E-mail",
		Fields: []driver.Field{
			{Key: "host", Label: "Mail server", Type: "text", Required: true, Help: "smtp.example.com, with :port when not the usual one"},
			{Key: "security", Label: "Encryption", Type: "select", Default: "STARTTLS", Options: []string{"STARTTLS", "TLS", "None"}},
			{Key: "username", Label: "Username", Type: "text"},
			{Key: "password", Label: "Password", Type: "password", Secret: true},
			{Key: "from", Label: "From", Type: "text", Required: true},
			{Key: "to", Label: "To", Type: "text", Required: true, Help: "Several addresses with commas"},
		}, send: sendEmail},
	{ID: "webhook", Name: "Webhook", Help: "Posts JSON. With a key, X-NetToolBox-Signature holds sha256= and the HMAC of X-NetToolBox-Timestamp, a dot and the body.",
		Fields: []driver.Field{
			{Key: "url", Label: "URL", Type: "text", Required: true},
			{Key: "key", Label: "Signing key", Type: "password", Secret: true},
		}, send: sendWebhook},
	{ID: "ntfy", Name: "ntfy", Help: "Push messages to the ntfy app. Anyone who knows a topic on ntfy.sh can read it, so pick a name nobody guesses.",
		Fields: []driver.Field{
			{Key: "server", Label: "Server", Type: "text", Default: "https://ntfy.sh", Required: true},
			{Key: "topic", Label: "Topic", Type: "text", Required: true},
			{Key: "token", Label: "Access token", Type: "password", Secret: true, Help: "For a protected topic"},
		}, send: sendNtfy},
	{ID: TypeDesktop, Name: "This computer", Help: "Notifications of the system, while NetToolBox is running. A click opens the page that says more.", Fields: []driver.Field{}},
}

// ChannelTypes are those there can be here.
func (s *Service) ChannelTypes() []ChannelType {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(channelTypes), func(t ChannelType) bool {
		return t.ID == TypeDesktop && s.popup == nil && !s.hasDesktop() // one that came with the data has to have a name
	})
}

func (s *Service) hasDesktop() bool {
	return slices.ContainsFunc(s.channels, func(c Channel) bool { return c.Type == TypeDesktop })
}

// OnDesktop is called by the desktop app before Run: alerts can be shown on this computer. The first time
// a channel for it is made, so somebody who only started the app is told too.
func (s *Service) OnDesktop(show func(title, text, path string) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.popup = show
	if s.desktop {
		return nil
	}
	s.desktop = true
	old := s.channels
	if !s.hasDesktop() {
		t, _ := typeOf(TypeDesktop)
		s.channels = append(slices.Clone(s.channels), Channel{ID: newID(), Type: t.ID, Name: t.Name, On: true, Recovery: true})
	}
	if err := s.saveConf(); err != nil {
		s.channels, s.desktop = old, false
		return err
	}
	return nil
}

func (s *Service) sendDesktop(m message) error {
	s.mu.Lock()
	show := s.popup
	s.mu.Unlock()
	if show == nil {
		return errors.New("only the desktop app shows notifications of the system")
	}
	return show(popup(m))
}

func typeOf(id string) (ChannelType, bool) {
	i := slices.IndexFunc(channelTypes, func(t ChannelType) bool { return t.ID == id })
	if i < 0 {
		return ChannelType{}, false
	}
	return channelTypes[i], true
}

// ChannelView is a channel as the API shows it.
type ChannelView struct {
	Channel
	Secrets    any      `json:"secrets,omitempty"` // hides the sealed ones
	SecretsSet []string `json:"secretsSet"`
	Health     Health   `json:"health"`
}

func (s *Service) view(c Channel) ChannelView {
	v := ChannelView{Channel: c, SecretsSet: []string{}, Health: s.health[c.ID]}
	v.Channel.Secrets = nil
	for k := range c.Secrets {
		v.SecretsSet = append(v.SecretsSet, k)
	}
	slices.Sort(v.SecretsSet)
	for _, d := range s.outbox {
		if d.Channel == c.ID {
			v.Health.Waiting++
		}
	}
	return v
}

func (s *Service) Channels() []ChannelView {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []ChannelView{}
	for _, c := range s.channels {
		out = append(out, s.view(c))
	}
	return out
}

var ErrNoChannel = errors.New("no such channel")

// SaveChannel makes a channel (ID empty) or changes one. A secret that is absent keeps its value, an
// empty one is removed.
func (s *Service) SaveChannel(in Channel) (ChannelView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := -1
	if in.ID != "" {
		if i = slices.IndexFunc(s.channels, func(c Channel) bool { return c.ID == in.ID }); i < 0 {
			return ChannelView{}, ErrNoChannel
		}
		if s.channels[i].Type != in.Type {
			return ChannelView{}, errors.New("the type of a channel cannot be changed")
		}
	}
	plain, err := s.complete(in, i)
	if err != nil {
		return ChannelView{}, err
	}
	t, _ := typeOf(in.Type)
	if in.Type == "telegram" && plain["chat"] == "" {
		return ChannelView{}, errors.New("chat is required; press Send test to see the chats the bot knows")
	}
	c := in
	if c.ID == "" {
		c.ID = newID()
	}
	if c.Name = strings.TrimSpace(c.Name); c.Name == "" {
		c.Name = t.Name
	}
	c.Config, c.Secrets = map[string]string{}, map[string]string{}
	for _, f := range t.Fields {
		v := plain[f.Key]
		if v == "" {
			continue
		}
		if !f.Secret {
			c.Config[f.Key] = v
			continue
		}
		if c.Secrets[f.Key], err = s.box.Seal(v, "alerts/"+c.ID+"/"+f.Key); err != nil {
			return ChannelView{}, err
		}
	}
	old := s.channels
	s.channels = slices.Clone(s.channels)
	if i < 0 {
		s.channels = append(s.channels, c)
	} else {
		s.channels[i] = c
		for _, d := range s.outbox { // it may work now
			if d.Channel == c.ID {
				d.Next = time.Time{}
			}
		}
	}
	if err := s.saveConf(); err != nil {
		s.channels = old
		return ChannelView{}, err
	}
	return s.view(c), nil
}

func (s *Service) DeleteChannel(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.channels, func(c Channel) bool { return c.ID == id })
	if i < 0 {
		return ErrNoChannel
	}
	s.channels = slices.Delete(slices.Clone(s.channels), i, i+1)
	delete(s.health, id)
	return s.saveConf()
}

// complete gives the settings a channel would work with: the input, the saved secrets it leaves out
// (i is the saved channel, or -1) and the defaults. It checks them too.
func (s *Service) complete(in Channel, i int) (conf, error) {
	t, ok := typeOf(in.Type)
	if !ok {
		return nil, errors.New("no such channel type")
	}
	c := conf{}
	for _, f := range t.Fields {
		var v string
		if f.Secret {
			given := false
			if v, given = in.Secrets[f.Key]; !given && i >= 0 && s.channels[i].Secrets[f.Key] != "" {
				var err error
				if v, err = s.box.Unseal(s.channels[i].Secrets[f.Key], "alerts/"+in.ID+"/"+f.Key); err != nil {
					return nil, fmt.Errorf("%s: %w", f.Label, err)
				}
			}
		} else {
			v = in.Config[f.Key]
		}
		v = strings.TrimSpace(v)
		if v == "" && f.Default != nil {
			v = fmt.Sprint(f.Default)
		}
		if v == "" && f.Required {
			return nil, fmt.Errorf("%s is required", f.Label)
		}
		if len(f.Options) > 0 && !slices.Contains(f.Options, v) {
			return nil, fmt.Errorf("%s: choose one of %s", f.Label, strings.Join(f.Options, ", "))
		}
		if strings.ContainsAny(v, "\r\n") {
			return nil, fmt.Errorf("%s has to be one line", f.Label)
		}
		c[f.Key] = v
	}
	for _, k := range []string{"url", "server"} {
		if v := c[k]; v != "" {
			if u, err := url.Parse(v); err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
				return nil, errors.New("the address has to start with https:// or http://")
			}
		}
	}
	if in.Type == "email" {
		if _, err := mail.ParseAddress(c["from"]); err != nil {
			return nil, errors.New("From is not an e-mail address")
		}
		if _, err := mail.ParseAddressList(c["to"]); err != nil {
			return nil, errors.New("To is not a list of e-mail addresses")
		}
	}
	return c, nil
}

// Test sends a message with settings that may not be saved yet.
func (s *Service) Test(ctx context.Context, in Channel) error {
	s.mu.Lock()
	i := -1
	if in.ID != "" {
		i = slices.IndexFunc(s.channels, func(c Channel) bool { return c.ID == in.ID && c.Type == in.Type })
	}
	c, err := s.complete(in, i)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	t, _ := typeOf(in.Type)
	ctx, cancel := context.WithTimeout(ctx, sendFor)
	defer cancel()
	const text = "Test message. Alerts will arrive here."
	return s.pass(ctx, t, c, message{subject: "Test message", body: text, test: true})
}

// File is a message with a document. E-mail and Telegram take one.
type File struct {
	Subject, Text string
	Name, Type    string
	Data          []byte
}

// SendFile sends it now, or says why not.
func (s *Service) SendFile(ctx context.Context, channel string, f File) error {
	s.mu.Lock()
	i := slices.IndexFunc(s.channels, func(c Channel) bool { return c.ID == channel })
	if i < 0 {
		s.mu.Unlock()
		return errors.New("The channel it was sent through is gone")
	}
	c := s.channels[i]
	s.mu.Unlock()
	switch {
	case !c.On:
		return fmt.Errorf("The channel %s is off", c.Name)
	case c.Type != "email" && c.Type != "telegram":
		return fmt.Errorf("%s takes no files", c.Name)
	}
	ctx, cancel := context.WithTimeout(ctx, sendFor)
	defer cancel()
	return s.send(ctx, c, message{subject: f.Subject, body: f.Text, file: &f})
}

func (s *Service) send(ctx context.Context, ch Channel, m message) error {
	c := conf{}
	for k, v := range ch.Config {
		c[k] = v
	}
	for k, v := range ch.Secrets {
		p, err := s.box.Unseal(v, "alerts/"+ch.ID+"/"+k)
		if err != nil {
			return err
		}
		c[k] = p
	}
	t, ok := typeOf(ch.Type)
	if !ok {
		return errors.New("no such channel type")
	}
	return s.pass(ctx, t, c, m)
}

func (s *Service) pass(ctx context.Context, t ChannelType, c conf, m message) error {
	if t.ID == TypeDesktop {
		return s.sendDesktop(m)
	}
	return hide(t.send(ctx, c, m), c)
}

// hide keeps secrets out of an error: Telegram has the token in the address.
func hide(err error, c conf) error {
	if err == nil {
		return nil
	}
	text := err.Error()
	for _, k := range []string{"token", "password", "key"} {
		if len(c[k]) > 3 {
			text = strings.ReplaceAll(text, c[k], "…")
			text = strings.ReplaceAll(text, url.PathEscape(c[k]), "…")
		}
	}
	return &sendError{text: text, wait: retryAfter(err)}
}

type sendError struct {
	text string
	wait time.Duration // the service asked to wait this long
}

func (e *sendError) Error() string { return e.text }

func retryAfter(err error) time.Duration {
	var se *sendError
	if errors.As(err, &se) {
		return se.wait
	}
	return 0
}

// --- HTTP channels ---

var client = &http.Client{
	Transport:     &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: netx.Dialer().DialContext, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: time.Minute},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func post(ctx context.Context, to string, body []byte, head map[string]string) ([]byte, error) {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, to, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("User-Agent", "NetToolBox")
	for k, v := range head {
		r.Header.Set(k, v)
	}
	res, err := client.Do(r)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("%s: %s", r.URL.Host, short(err))
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode/100 == 2 {
		return b, nil
	}
	text := fmt.Sprintf("%s answered %s", r.URL.Host, res.Status)
	var said struct {
		Description string `json:"description"` // Telegram
		Error       any    `json:"error"`       // ntfy and many others
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if json.Unmarshal(b, &said) == nil {
		if e, ok := said.Error.(string); ok && said.Description == "" {
			said.Description = e
		}
		if said.Description != "" {
			text += ": " + clip(said.Description, 200)
		}
	}
	if loc := res.Header.Get("Location"); res.StatusCode/100 == 3 && loc != "" {
		text += "; use the address it points to"
	}
	wait := said.Parameters.RetryAfter
	if n, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil {
		wait = max(wait, n)
	}
	return nil, &sendError{text: text, wait: min(time.Duration(max(wait, 0))*time.Second, time.Hour)}
}

func short(err error) string {
	if strings.Contains(err.Error(), "certificate") {
		return "its certificate is not trusted"
	}
	return netx.Short(err)
}

func sendTelegram(ctx context.Context, c conf, m message) error {
	base := strings.TrimRight(c["server"], "/") + "/bot" + url.PathEscape(c["token"])
	if c["chat"] == "" {
		return telegramChats(ctx, base)
	}
	if m.file != nil {
		return telegramFile(ctx, base, c, m)
	}
	body := map[string]any{"chat_id": c["chat"], "text": clip(m.body, 4000), "disable_web_page_preview": true}
	if c["thread"] != "" {
		n, err := strconv.Atoi(c["thread"])
		if err != nil {
			return errors.New("Topic has to be a number")
		}
		body["message_thread_id"] = n
	}
	b, _ := json.Marshal(body)
	_, err := post(ctx, base+"/sendMessage", b, nil)
	return err
}

func telegramFile(ctx context.Context, base string, c conf, m message) error {
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	w.WriteField("chat_id", c["chat"])
	if c["thread"] != "" {
		w.WriteField("message_thread_id", c["thread"])
	}
	w.WriteField("caption", clip(m.subject+"\n\n"+m.body, 1000)) // Telegram takes 1024 characters
	f, err := w.CreateFormFile("document", m.file.Name)
	if err != nil {
		return err
	}
	f.Write(m.file.Data)
	w.Close()
	_, err = post(ctx, base+"/sendDocument", b.Bytes(), map[string]string{"Content-Type": w.FormDataContentType()})
	return err
}

// telegramChats: nobody knows the number of a chat by heart, but the bot has just seen it.
func telegramChats(ctx context.Context, base string) error {
	b, err := post(ctx, base+"/getUpdates", []byte(`{"limit":100}`), nil)
	if err != nil {
		return err
	}
	type chat struct {
		ID                         int64
		Title, Username, FirstName string
	}
	var res struct {
		Result []map[string]json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(b, &res); err != nil {
		return errors.New("Telegram gave an answer that makes no sense")
	}
	var seen []string
	for _, u := range res.Result {
		for _, raw := range u {
			var in struct {
				Chat struct {
					ID        int64  `json:"id"`
					Title     string `json:"title"`
					Username  string `json:"username"`
					FirstName string `json:"first_name"`
				} `json:"chat"`
			}
			if json.Unmarshal(raw, &in) != nil || in.Chat.ID == 0 {
				continue
			}
			ch := chat(in.Chat)
			name := strings.TrimSpace(ch.Title + " " + ch.FirstName)
			if name == "" {
				name = ch.Username
			}
			if t := fmt.Sprintf("%d (%s)", ch.ID, clip(name, 60)); !slices.Contains(seen, t) {
				seen = append(seen, t)
			}
		}
	}
	if len(seen) == 0 {
		return errors.New("The token works, but the bot has seen no chat yet. Write it a message and press Send test again")
	}
	return errors.New("The token works. Put one of these numbers into Chat: " + strings.Join(seen, ", "))
}

func sendNtfy(ctx context.Context, c conf, m message) error {
	prio, tag := 3, "white_check_mark"
	for _, l := range m.lines {
		if l.begun && !l.over {
			tag = "warning"
			if l.Level == model.LevelFault {
				prio = 4
			}
		}
	}
	b, _ := json.Marshal(map[string]any{"topic": c["topic"], "title": clip("NetToolBox: "+m.subject, 200), "message": clip(m.body, 3500),
		"priority": prio, "tags": []string{tag}})
	head := map[string]string{}
	if c["token"] != "" {
		head["Authorization"] = "Bearer " + c["token"]
	}
	_, err := post(ctx, strings.TrimRight(c["server"], "/")+"/", b, head)
	return err
}

func sendWebhook(ctx context.Context, c conf, m message) error {
	type item struct {
		Alert
		Status string `json:"status"` // open, over
	}
	now := time.Now().UTC()
	items := []item{}
	for _, l := range m.lines {
		it := item{Alert: l.Alert, Status: "open"}
		if l.over || isEvent(l.Kind) {
			it.Status = "over"
		}
		items = append(items, it)
	}
	b, err := json.Marshal(map[string]any{"app": "NetToolBox", "version": 1, "test": m.test, "sent": now, "text": m.body, "alerts": items})
	if err != nil {
		return err
	}
	head := map[string]string{}
	if c["key"] != "" {
		ts := strconv.FormatInt(now.Unix(), 10)
		mac := hmac.New(sha256.New, []byte(c["key"]))
		mac.Write([]byte(ts + "."))
		mac.Write(b)
		head["X-NetToolBox-Timestamp"] = ts
		head["X-NetToolBox-Signature"] = "sha256=" + hex.EncodeToString(mac.Sum(nil))
	}
	_, err = post(ctx, c["url"], b, head)
	return err
}

// --- e-mail ---

func sendEmail(ctx context.Context, c conf, m message) error {
	host, port, err := net.SplitHostPort(c["host"])
	if err != nil {
		host, port = c["host"], map[string]string{"TLS": "465", "None": "25"}[c["security"]]
		if port == "" {
			port = "587"
		}
	}
	from, err := mail.ParseAddress(c["from"])
	if err != nil {
		return err
	}
	to, err := mail.ParseAddressList(c["to"])
	if err != nil {
		return err
	}
	fail := func(err error) error {
		var ce *tls.CertificateVerificationError
		if errors.As(err, &ce) {
			return fmt.Errorf("%s: its certificate is not trusted", host)
		}
		return fmt.Errorf("%s: %s", host, netx.Short(err))
	}
	conn, err := netx.Dialer().DialContext(ctx, "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return fail(err)
	}
	defer conn.Close()
	if t, ok := ctx.Deadline(); ok {
		conn.SetDeadline(t)
	}
	tc := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if c["security"] == "TLS" {
		conn = tls.Client(conn, tc)
	}
	cl, err := smtp.NewClient(conn, host)
	if err != nil {
		return fail(err)
	}
	defer cl.Close()
	if c["security"] == "STARTTLS" {
		if ok, _ := cl.Extension("STARTTLS"); !ok {
			return fmt.Errorf("%s does not offer STARTTLS", host)
		}
		if err := cl.StartTLS(tc); err != nil {
			return fail(err)
		}
	}
	if c["username"] != "" {
		if err := cl.Auth(&login{host: host, user: c["username"], pass: c["password"], open: c["security"] == "None"}); err != nil {
			return fail(err)
		}
	}
	if err := cl.Mail(from.Address); err != nil {
		return fail(err)
	}
	var addrs []string
	for _, a := range to {
		if err := cl.Rcpt(a.Address); err != nil {
			return fail(err)
		}
		addrs = append(addrs, a.String())
	}
	w, err := cl.Data()
	if err != nil {
		return fail(err)
	}
	now := time.Now()
	_, domain, _ := strings.Cut(from.Address, "@")
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\nAuto-Submitted: auto-generated\r\n"+
		"MIME-Version: 1.0\r\n",
		from, strings.Join(addrs, ", "), mime.QEncoding.Encode("utf-8", oneLine(clip("NetToolBox: "+m.subject, 200))), now.Format(time.RFC1123Z), newID(), domain)
	part := func(kind, more string, data []byte) {
		fmt.Fprintf(&b, "Content-Type: %s\r\n%sContent-Transfer-Encoding: base64\r\n\r\n", kind, more)
		text := base64.StdEncoding.EncodeToString(data)
		for len(text) > 76 {
			b.WriteString(text[:76] + "\r\n")
			text = text[76:]
		}
		b.WriteString(text + "\r\n")
	}
	body := []byte(strings.ReplaceAll(m.body, "\n", "\r\n") + "\r\n")
	if m.file == nil {
		part("text/plain; charset=utf-8", "", body)
	} else {
		edge := newID() + newID()
		fmt.Fprintf(&b, "Content-Type: multipart/mixed; boundary=%s\r\n\r\n--%s\r\n", edge, edge)
		part("text/plain; charset=utf-8", "", body)
		fmt.Fprintf(&b, "--%s\r\n", edge)
		part(m.file.Type, "Content-Disposition: "+mime.FormatMediaType("attachment", map[string]string{"filename": m.file.Name})+"\r\n", m.file.Data)
		fmt.Fprintf(&b, "--%s--\r\n", edge)
	}
	if _, err := io.WriteString(w, b.String()); err != nil {
		return fail(err)
	}
	if err := w.Close(); err != nil {
		return fail(err)
	}
	cl.Quit()
	return nil
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// login does AUTH PLAIN, or LOGIN with servers that know only that. The password goes in the clear only
// when the user chose no encryption.
type login struct {
	host, user, pass string
	open, plain      bool
}

func (l *login) Start(si *smtp.ServerInfo) (string, []byte, error) {
	if !si.TLS && !l.open {
		return "", nil, errors.New("the connection is not encrypted")
	}
	if len(si.Auth) == 0 {
		return "", nil, errors.New("the server takes no login; leave the username empty")
	}
	if !slices.Contains(si.Auth, "PLAIN") && slices.Contains(si.Auth, "LOGIN") {
		return "LOGIN", nil, nil
	}
	l.plain = true
	return "PLAIN", []byte("\x00" + l.user + "\x00" + l.pass), nil
}

func (l *login) Next(ask []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	if l.plain {
		return nil, errors.New("the server asks for more than a password")
	}
	if strings.HasPrefix(strings.ToLower(string(ask)), "user") {
		return []byte(l.user), nil
	}
	return []byte(l.pass), nil
}
