package traffic

import "testing"

func TestResourceType(t *testing.T) {
	cases := []struct {
		name string
		r    Request
		want string
	}{
		{"blocked", Request{Blocked: true, Decrypted: true, URL: "https://a.example/x.js"}, ResourceUnknown},
		{"opaque", Request{Decrypted: false, URL: "https://a.example/x.js"}, ResourceUnknown},
		{"script path", Request{Decrypted: true, URL: "https://a.example/app.js"}, ResourceScript},
		{"css path", Request{Decrypted: true, URL: "https://a.example/app.css?v=1"}, ResourceStylesheet},
		{"image path", Request{Decrypted: true, URL: "https://a.example/logo.png"}, ResourceImage},
		{"font path", Request{Decrypted: true, URL: "https://a.example/r.woff2"}, ResourceFont},
		{"media path", Request{Decrypted: true, URL: "https://a.example/clip.mp4"}, ResourceMedia},
		{"html path", Request{Decrypted: true, URL: "https://a.example/index.html"}, ResourceDocument},
		{"json mime", Request{Decrypted: true, URL: "https://a.example/v1/login", ResponseHeaders: []Header{{Name: "Content-Type", Value: "application/json; charset=utf-8"}}}, ResourceXHR},
		{"js mime beats path", Request{Decrypted: true, URL: "https://a.example/unknown", ResponseHeaders: []Header{{Name: "Content-Type", Value: "application/javascript"}}}, ResourceScript},
		{"unknown api", Request{Decrypted: true, Method: "GET", URL: "https://a.example/v1/login"}, ResourceUnknown},
		{"xhr header", Request{Decrypted: true, URL: "https://a.example/v1/x", Headers: []Header{{Name: "X-Requested-With", Value: "XMLHttpRequest"}}}, ResourceXHR},
	}
	for _, tc := range cases {
		if got := ResourceType(tc.r); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}
