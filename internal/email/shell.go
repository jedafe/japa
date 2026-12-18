package email

import (
	"bytes"
	"html/template"
	"strings"
)

// ShellOptions configures the shared branded shell used by transactional
// emails. The shell is intentionally table-based with inline styles: mailbox
// clients strip external stylesheets and many strip <style> blocks.
type ShellOptions struct {
	SiteName        string
	SiteURL         string
	SupportURL      string
	LogoURL         string // Dark-on-light wordmark for the white header.
	LogoDarkURL     string // White wordmark for the dark footer.
	Title           string
	Preheader       string
	Badge           string
	BadgeColor      string
	BadgeBackground string
}

type shellTemplateData struct {
	ShellOptions
	Content template.HTML
}

var brandedShellTmpl = template.Must(template.New("branded_shell").Parse(`<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>{{.Title}}</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
{{if .Preheader}}<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">{{.Preheader}}</div>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color:#eef4f2;margin:0;padding:0;width:100%;">
  <tr>
    <td align="center" style="padding:32px 12px;">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="width:100%;max-width:600px;background-color:#ffffff;border:1px solid #dbe8e4;border-radius:18px;overflow:hidden;box-shadow:0 12px 34px rgba(7,26,53,0.10);">
        <tr>
          <td style="height:5px;line-height:5px;font-size:0;background-color:#0f766e;background-image:linear-gradient(90deg,#0f766e 0%,#14b8a6 54%,#84cc16 100%);">&nbsp;</td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:22px 32px;border-bottom:1px solid #e4eeeb;">
            <table role="presentation" width="100%" cellpadding="0" cellspacing="0">
              <tr>
                <td align="left" valign="middle">
                  {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" width="132" height="44" style="display:block;width:132px;max-width:132px;height:auto;border:0;outline:none;text-decoration:none;" />{{else}}<h1 style="margin:0;color:#071a35;font-size:24px;line-height:1.2;font-weight:800;letter-spacing:-0.03em;">{{.SiteName}}</h1>{{end}}
                </td>
                <td align="right" valign="middle">
                  {{if .Badge}}<span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:{{.BadgeBackground}};color:{{.BadgeColor}};font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">{{.Badge}}</span>{{end}}
                </td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
            {{.Content}}
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;•&nbsp;&nbsp;</span>{{end}}
              {{if .SupportURL}}<a href="{{.SupportURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Contact support</a>{{end}}
            </p>
          </td>
        </tr>
      </table>
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="width:100%;max-width:600px;">
        <tr>
          <td align="center" style="padding:18px 24px 0;color:#728397;font-size:11px;line-height:1.55;">
            You received this email because it relates to your {{.SiteName}} account or subscriptions.
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>`))

// RenderBrandedShell wraps already-rendered, already-escaped content HTML in
// the shared branded document shell. Callers must only pass trusted or
// html/template-rendered markup as content; arbitrary user input must be
// rendered through a template first.
func RenderBrandedShell(content template.HTML, opts ShellOptions) (string, error) {
	if opts.SiteName == "" {
		opts.SiteName = "japa.to"
	}
	if opts.Title == "" {
		opts.Title = opts.SiteName
	}
	if opts.SupportURL == "" && opts.SiteURL != "" {
		opts.SupportURL = strings.TrimRight(opts.SiteURL, "/") + "/contact"
	}
	if opts.BadgeColor == "" {
		opts.BadgeColor = "#0f766e"
	}
	if opts.BadgeBackground == "" {
		opts.BadgeBackground = "#ccfbf1"
	}

	var out bytes.Buffer
	if err := brandedShellTmpl.Execute(&out, shellTemplateData{ShellOptions: opts, Content: content}); err != nil {
		return "", err
	}

	return out.String(), nil
}

func shellOptionsFor(data TemplateData, title, preheader, badge, badgeColor, badgeBackground string) ShellOptions {
	return ShellOptions{
		SiteName:        data.SiteName,
		SiteURL:         data.SiteURL,
		SupportURL:      data.SupportURL,
		LogoURL:         data.LogoURL,
		LogoDarkURL:     data.LogoDarkURL,
		Title:           title,
		Preheader:       preheader,
		Badge:           badge,
		BadgeColor:      badgeColor,
		BadgeBackground: badgeBackground,
	}
}
