package mail

import (
	"bytes"
	"html/template"
	textTemplate "text/template"
)

// LoginCodeData: correo con el código de acceso al panel.
type LoginCodeData struct {
	Name    string
	Code    string // 6 dígitos
	Minutes int
}

var codeHTML = template.Must(template.New("code").Parse(`<!doctype html>
<html lang="es"><body style="margin:0;background:#F2F1EC;font-family:'IBM Plex Sans',Arial,sans-serif;color:#0D1B17;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="padding:32px 12px;">
<tr><td align="center">
<table role="presentation" width="480" cellpadding="0" cellspacing="0" style="max-width:480px;background:#FFFFFF;border-radius:12px;border:1px solid #DCD9CE;">
<tr><td style="padding:24px 28px;background:#0B6E53;border-radius:12px 12px 0 0;color:#FFFFFF;font-size:18px;font-weight:700;">Vigía · Administración</td></tr>
<tr><td style="padding:28px;">
<p style="margin:0 0 8px;font-size:20px;font-weight:700;">Hola, {{.Name}}</p>
<p style="margin:0 0 20px;font-size:15px;line-height:22px;color:#4A5852;">Usa este código para entrar al panel de administración. Vence en {{.Minutes}} minutos.</p>
<p style="margin:0 0 20px;padding:16px;text-align:center;font-family:'IBM Plex Mono',Consolas,monospace;font-size:32px;letter-spacing:10px;font-weight:700;background:#F2F1EC;border-radius:8px;">{{.Code}}</p>
<p style="margin:0;font-size:13px;line-height:19px;color:#4A5852;">Si no intentaste entrar, ignora este correo: nadie podrá acceder sin el código.</p>
</td></tr>
</table>
</td></tr></table></body></html>`))

var codeText = textTemplate.Must(textTemplate.New("code").Parse(`Hola, {{.Name}}

Tu código para entrar al panel de administración de Vigía es: {{.Code}}
Vence en {{.Minutes}} minutos.

Si no intentaste entrar, ignora este correo.
`))

// LoginCode arma el correo con el código de acceso.
func LoginCode(to string, d LoginCodeData) (Message, error) {
	var h, t bytes.Buffer
	if err := codeHTML.Execute(&h, d); err != nil {
		return Message{}, err
	}
	if err := codeText.Execute(&t, d); err != nil {
		return Message{}, err
	}
	return Message{To: to, Subject: d.Code + " es tu código de acceso · Vigía Admin", HTML: h.String(), Text: t.String()}, nil
}
