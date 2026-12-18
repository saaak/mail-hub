package core

import "testing"

func TestCodeFromMessage(t *testing.T) {
	cases := []struct {
		name    string
		title   string
		message string
		want    string
	}{
		{
			name:    "mailhub first line",
			title:   "123456 · 登录",
			message: "123456\n用途: 登录\n来源: me@example.com",
			want:    "123456",
		},
		{
			name:    "alphanumeric with dashes",
			title:   "AB12-CD34 · 注册",
			message: "AB12-CD34\n用途: 注册",
			want:    "AB12-CD34",
		},
		{
			name:    "title with no purpose",
			title:   "验证码 654321",
			message: "654321\n来源: test@example.com",
			want:    "654321",
		},
		{
			name:    "title fallback",
			title:   "654321 · 登录",
			message: "请查看邮件",
			want:    "654321",
		},
		{
			name:    "ordinary text is not a code",
			title:   "hello world",
			message: "hello world",
			want:    "",
		},
		{
			name:    "empty",
			title:   "",
			message: "",
			want:    "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CodeFromMessage(tc.title, tc.message); got != tc.want {
				t.Fatalf("CodeFromMessage = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestContextFromMessage(t *testing.T) {
	got := ContextFromMessage("123456\r\n用途: 登录\r\n来源: a@example.com\r\n")
	want := "用途: 登录\n来源: a@example.com"
	if got != want {
		t.Fatalf("ContextFromMessage = %q, want %q", got, want)
	}
}
