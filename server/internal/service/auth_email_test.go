package service

import (
	"bytes"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"testing"

	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/common"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/config"
	"github.com/JunLang-7/sduzg-alumin-platform/server/internal/model"
)

func TestEmailCodeMessageUsesAlumniGreeting(t *testing.T) {
	const platform = "山大政管全球校友数字化平台与院史在线平台"
	const recipient = "alumni@example.com"
	const code = "123456"

	for _, tt := range []struct {
		name    string
		profile *model.AlumniProfile
		err     error
		want    string
	}{
		{name: "male", profile: &model.AlumniProfile{Name: "张三", Gender: ptr("男")}, want: "张三先生"},
		{name: "female", profile: &model.AlumniProfile{Name: " 李四 ", Gender: ptr("女")}, want: "李四女士"},
		{name: "missing gender", profile: &model.AlumniProfile{Name: "王五"}, want: "王五先生/女士"},
		{name: "unknown gender", profile: &model.AlumniProfile{Name: "王五", Gender: ptr("未填")}, want: "王五先生/女士"},
		{name: "missing name", profile: &model.AlumniProfile{Name: " ", Gender: ptr("女")}, want: "校友"},
		{name: "no unique match", err: common.ErrAlumniNotFound, want: "校友"},
		{name: "lookup unavailable", err: common.ErrDatabaseUnavailable, want: "校友"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := config.Config{Email: config.EmailConfig{
				Enabled: true, Host: "smtp.example.com", Port: 465, Username: "sender@example.com", Password: "test",
			}}
			alumni := &fakeAlumniStore{profile: tt.profile, findErr: tt.err}
			svc := NewAuthService(nil, alumni, nil, nil, cfg)
			sender := svc.codeSender.(*routedCodeSender).email.(*EmailSender)
			msg, err := sender.buildCodeMessage(t.Context(), recipient, code)
			if err != nil {
				t.Fatal(err)
			}

			var wire bytes.Buffer
			if _, err := msg.WriteTo(&wire); err != nil {
				t.Fatal(err)
			}
			message, err := mail.ReadMessage(&wire)
			if err != nil {
				t.Fatal(err)
			}
			subject, err := new(mime.WordDecoder).DecodeHeader(message.Header.Get("Subject"))
			if err != nil || subject != platform+"登录验证码" {
				t.Fatalf("subject = %q, err = %v", subject, err)
			}
			body, err := io.ReadAll(quotedprintable.NewReader(message.Body))
			if err != nil {
				t.Fatal(err)
			}
			bodyText := strings.ReplaceAll(string(body), "\r\n", "\n")
			if !strings.HasPrefix(bodyText, "亲爱的"+tt.want+"，\n") ||
				!strings.Contains(bodyText, "感谢您登录"+platform+"。") ||
				!strings.Contains(bodyText, "邮箱验证码："+code+"。该验证码5分钟内有效。") ||
				!strings.Contains(bodyText, "祝好，\n"+platform+"\n") || strings.Contains(bodyText, recipient) {
				t.Fatalf("unexpected email body: %q", bodyText)
			}
		})
	}
}
