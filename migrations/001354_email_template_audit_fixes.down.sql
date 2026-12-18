-- 001354 down — restore the post-001352 template content for rows still
-- carrying the post-001354 audit-pass content.


-- academy_course_approved: restore post-001352 content.
UPDATE email_templates
SET subject = $email${{.Title}}$email$,
    html_body = $email$<!DOCTYPE html>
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
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your course was approved.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#d1fae5;color:#059669;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Academy</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your course was approved</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Your academy course passed review and is ready for learners.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-left:5px solid #059669;border-radius:12px;">
  <tr>
    <td style="padding:17px 18px;">
      {{if .TypeLabel}}<p style="margin:0 0 7px;color:#059669;font-size:11px;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">{{.TypeLabel}}</p>{{end}}
      <h3 style="margin:0 0 9px;color:#071a35;font-size:17px;line-height:1.35;font-weight:800;">{{.Title}}</h3>
      <p style="margin:0;color:#334155;font-size:14px;line-height:1.6;white-space:pre-wrap;">{{.Body}}</p>
    </td>
  </tr>
</table>

{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#059669;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">{{if .CTALabel}}{{.CTALabel}}{{else}}View details{{end}}</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{.Title}}

{{.Body}}{{if .ActionURL}}

{{if .CTALabel}}{{.CTALabel}}{{else}}View details{{end}}: {{.ActionURL}}{{end}}

Need help? {{.SupportURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": false, "description": "Brand name"}, {"name": "Title", "required": true, "description": "Notification title or subject line"}, {"name": "Body", "required": true, "description": "Notification body text"}, {"name": "TypeLabel", "required": false, "description": "Notification category label supplied by the notification pipeline"}, {"name": "ActionURL", "required": false, "description": "Primary action or deep-link URL"}, {"name": "CTALabel", "required": false, "description": "Primary button label supplied by the notification pipeline"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'academy_course_approved'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '70b703411a7b42b1687bfcbca0d8bc3c';


-- academy_instructor_approved: restore post-001352 content.
UPDATE email_templates
SET subject = $email${{.Title}}$email$,
    html_body = $email$<!DOCTYPE html>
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
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your instructor application was approved.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#d1fae5;color:#059669;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Academy</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your instructor application was approved</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">You can now create and manage learning content as an academy instructor.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-left:5px solid #059669;border-radius:12px;">
  <tr>
    <td style="padding:17px 18px;">
      {{if .TypeLabel}}<p style="margin:0 0 7px;color:#059669;font-size:11px;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">{{.TypeLabel}}</p>{{end}}
      <h3 style="margin:0 0 9px;color:#071a35;font-size:17px;line-height:1.35;font-weight:800;">{{.Title}}</h3>
      <p style="margin:0;color:#334155;font-size:14px;line-height:1.6;white-space:pre-wrap;">{{.Body}}</p>
    </td>
  </tr>
</table>

{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#059669;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">{{if .CTALabel}}{{.CTALabel}}{{else}}View details{{end}}</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{.Title}}

{{.Body}}{{if .ActionURL}}

{{if .CTALabel}}{{.CTALabel}}{{else}}View details{{end}}: {{.ActionURL}}{{end}}

Need help? {{.SupportURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": false, "description": "Brand name"}, {"name": "Title", "required": true, "description": "Notification title or subject line"}, {"name": "Body", "required": true, "description": "Notification body text"}, {"name": "TypeLabel", "required": false, "description": "Notification category label supplied by the notification pipeline"}, {"name": "ActionURL", "required": false, "description": "Primary action or deep-link URL"}, {"name": "CTALabel", "required": false, "description": "Primary button label supplied by the notification pipeline"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'academy_instructor_approved'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '8bc9a5b2b2d56dbaf4071f70e5c095b9';


-- appeal_resolved: restore post-001352 content.
UPDATE email_templates
SET subject = $email$[{{.SiteName}}] Your appeal has been reviewed$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>[{{.SiteName}}] Your appeal has been reviewed</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">The review of your appeal is complete.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#e0e7ff;color:#4f46e5;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Appeal</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your appeal has been reviewed</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Our moderation team completed the review of your appeal{{if .SubjectLabel}} for <strong>{{.SubjectLabel}}</strong>{{end}}.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
{{if .Outcome}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Outcome</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.Outcome}}</span>
  </td>
</tr>{{end}}
{{if .SubjectLabel}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Subject</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.SubjectLabel}}</span>
  </td>
</tr>{{end}}
</table>
{{if .ResolutionNote}}<p style="margin:0 0 8px;color:#64748b;font-size:13px;"><strong>Reviewer note:</strong></p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#f8fafc;border-left:4px solid #4f46e5;border-radius:10px;">
  <tr><td style="padding:15px 17px;color:#334155;font-size:14px;line-height:1.6;white-space:pre-wrap;">{{.ResolutionNote}}</td></tr>
</table>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#eff6ff;border:1px solid #bfdbfe;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#1e40af;font-size:13px;line-height:1.55;">Moderation decisions apply the community guidelines and the information available to the review team.</td>
  </tr>
</table>
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}Your appeal{{if .SubjectLabel}} for {{.SubjectLabel}}{{end}} has been reviewed.

Outcome: {{.Outcome}}
{{if .ResolutionNote}}Reviewer note: {{.ResolutionNote}}{{end}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "Outcome", "required": true, "description": "Appeal outcome"}, {"name": "ResolutionNote", "required": false, "description": "Reviewer resolution note"}, {"name": "SubjectLabel", "required": false, "description": "Human-readable subject of the appeal"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'appeal_resolved'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '59039755736b83cca54fceeffe498e8d';


-- broadcast: restore post-001352 content.
UPDATE email_templates
SET subject = $email${{.Title}}$email$,
    html_body = $email$<!DOCTYPE html>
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
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Announcement from {{.SiteName}}.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#e0e7ff;color:#4f46e5;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Announcement</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Announcement from {{.SiteName}}</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">The team shared an update that may be relevant to your account or community.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-left:5px solid #4f46e5;border-radius:12px;">
  <tr>
    <td style="padding:17px 18px;">
      {{if .TypeLabel}}<p style="margin:0 0 7px;color:#4f46e5;font-size:11px;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">{{.TypeLabel}}</p>{{end}}
      <h3 style="margin:0 0 9px;color:#071a35;font-size:17px;line-height:1.35;font-weight:800;">{{.Title}}</h3>
      <p style="margin:0;color:#334155;font-size:14px;line-height:1.6;white-space:pre-wrap;">{{.Body}}</p>
    </td>
  </tr>
</table>

{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#4f46e5;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">{{if .CTALabel}}{{.CTALabel}}{{else}}View details{{end}}</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{.Title}}

{{.Body}}{{if .ActionURL}}

{{if .CTALabel}}{{.CTALabel}}{{else}}View details{{end}}: {{.ActionURL}}{{end}}

Need help? {{.SupportURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": false, "description": "Brand name"}, {"name": "Title", "required": true, "description": "Notification title or subject line"}, {"name": "Body", "required": true, "description": "Notification body text"}, {"name": "TypeLabel", "required": false, "description": "Notification category label supplied by the notification pipeline"}, {"name": "ActionURL", "required": false, "description": "Primary action or deep-link URL"}, {"name": "CTALabel", "required": false, "description": "Primary button label supplied by the notification pipeline"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'broadcast'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'a3db24ae2948063fe4f93b3e2e87949d';


-- calendar_reminder: restore post-001352 content.
UPDATE email_templates
SET subject = $email${{.Title}}$email$,
    html_body = $email$<!DOCTYPE html>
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
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Upcoming event reminder.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#dbeafe;color:#2563eb;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Reminder</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Upcoming event reminder</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">One of your community events or important dates is coming up.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-left:5px solid #2563eb;border-radius:12px;">
  <tr>
    <td style="padding:17px 18px;">
      {{if .TypeLabel}}<p style="margin:0 0 7px;color:#2563eb;font-size:11px;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">{{.TypeLabel}}</p>{{end}}
      <h3 style="margin:0 0 9px;color:#071a35;font-size:17px;line-height:1.35;font-weight:800;">{{.Title}}</h3>
      <p style="margin:0;color:#334155;font-size:14px;line-height:1.6;white-space:pre-wrap;">{{.Body}}</p>
    </td>
  </tr>
</table>

{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#2563eb;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">{{if .CTALabel}}{{.CTALabel}}{{else}}View details{{end}}</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{.Title}}

{{.Body}}{{if .ActionURL}}

{{if .CTALabel}}{{.CTALabel}}{{else}}View details{{end}}: {{.ActionURL}}{{end}}

Need help? {{.SupportURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": false, "description": "Brand name"}, {"name": "Title", "required": true, "description": "Notification title or subject line"}, {"name": "Body", "required": true, "description": "Notification body text"}, {"name": "TypeLabel", "required": false, "description": "Notification category label supplied by the notification pipeline"}, {"name": "ActionURL", "required": false, "description": "Primary action or deep-link URL"}, {"name": "CTALabel", "required": false, "description": "Primary button label supplied by the notification pipeline"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'calendar_reminder'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'aea2a76586a7c89cb1404dbe7dd945fe';


-- certificate_issued: restore post-001352 content.
UPDATE email_templates
SET subject = $email$Your certificate for {{.CourseName}} is ready!$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Your certificate for {{.CourseName}} is ready!</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your certificate is ready to view and share.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#ede9fe;color:#6d28d9;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Certificate</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your certificate is ready</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 20px;">
  <tr>
    <td align="center" style="padding:16px;border-radius:12px;background-color:#f5f3ff;">
      <span style="display:inline-block;padding:7px 13px;border-radius:999px;background-color:#7c3aed;color:#ffffff;font-size:12px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">Certificate issued</span>
    </td>
  </tr>
</table>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">You have earned a certificate for <strong>{{.CourseName}}</strong>. It is ready to view, download, and share.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f5f3ff;border:1px solid #ddd6fe;border-radius:14px;">
  <tr>
    <td align="center" style="padding:22px 18px;">
      <p style="margin:0 0 6px;color:#5b21b6;font-size:11px;font-weight:800;letter-spacing:0.10em;text-transform:uppercase;">Certificate of completion</p>
      <p style="margin:0;color:#2e1065;font-size:20px;line-height:1.3;font-weight:800;">{{.CourseName}}</p>
    </td>
  </tr>
</table>
{{if .CertificateURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#7c3aed;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.CertificateURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">View certificate</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}Your certificate for {{.CourseName}} is ready.

View certificate: {{.CertificateURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "CourseName", "required": true, "description": "Course or learning track title"}, {"name": "CertificateURL", "required": true, "description": "Certificate viewer/download URL"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'certificate_issued'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '937cc48268c6df0fc47841deadfd97b9';


-- community_digest: restore post-001352 content.
UPDATE email_templates
SET subject = $email$Weekly Community Digest — {{.SiteName}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Weekly Community Digest — {{.SiteName}}</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Milestones, knowledge, and opportunities from this week.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#ccfbf1;color:#0f766e;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Digest</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Weekly Community Digest</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">The best of the community this week — milestones, practical knowledge, destination intelligence, and opportunities worth your attention.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
  <tr><td style="padding:18px;color:#334155;font-size:14px;line-height:1.7;">{{.DigestContent}}</td></tr>
</table>
{{if .SiteURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;"><tr><td align="center"><table role="presentation" cellpadding="0" cellspacing="0"><tr><td style="background-color:#0f766e;border-radius:10px;"><a href="{{.SiteURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Explore the community</a></td></tr></table></td></tr></table>{{end}}
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email$Weekly Community Digest — {{.SiteName}}

{{if .SiteURL}}Explore the community: {{.SiteURL}}{{end}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "DigestContent", "required": true, "description": "Pre-rendered digest items or sections"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'community_digest'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'fabb409591fd7dc01a277355dfe65c66';


-- course_completed: restore post-001352 content.
UPDATE email_templates
SET subject = $email$You completed {{.CourseName}}!$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>You completed {{.CourseName}}!</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Congratulations — you completed a course.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#d1fae5;color:#059669;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Academy</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Course completed</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 20px;">
  <tr>
    <td align="center" style="padding:16px;border-radius:12px;background-color:#ecfdf5;">
      <span style="display:inline-block;padding:7px 13px;border-radius:999px;background-color:#059669;color:#ffffff;font-size:12px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">Milestone unlocked</span>
    </td>
  </tr>
</table>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Congratulations — you completed <strong>{{.CourseName}}</strong>. That is real progress toward your next chapter.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#f0fdf4;border:1px solid #bbf7d0;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#166534;font-size:13px;line-height:1.55;">Keep the momentum going: review what you learned, save useful resources, and explore the next recommended step in your journey.</td>
  </tr>
</table>
{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#059669;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Continue learning</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}Congratulations — you completed {{.CourseName}}.

Continue learning: {{.ActionURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "ActionURL", "required": false, "description": "Primary action or deep-link URL"}, {"name": "CourseName", "required": true, "description": "Course or learning track title"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'course_completed'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '455a6c5c7ea2a7ff521a9af9f0cddd90';


-- email_changed: restore post-001352 content.
UPDATE email_templates
SET subject = $email$Your {{.SiteName}} email address has been updated$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Your {{.SiteName}} email address has been updated</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your account email was updated.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#ffedd5;color:#c2410c;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Security</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your email address changed</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 20px;">
  <tr>
    <td align="center" style="padding:16px;border-radius:12px;background-color:#fffbeb;">
      <span style="display:inline-block;padding:7px 13px;border-radius:999px;background-color:#d97706;color:#ffffff;font-size:12px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">Account security notice</span>
    </td>
  </tr>
</table>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">The email address on your {{.SiteName}} account was updated{{if .NewEmail}} to <strong>{{.NewEmail}}</strong>{{end}}. For your security, existing sessions were signed out.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#fffbeb;border:1px solid #fde68a;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#92400e;font-size:13px;line-height:1.55;"><strong>Did you make this change?</strong> If not, contact support immediately so we can help secure your account.</td>
  </tr>
</table>
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}The email address on your {{.SiteName}} account was updated{{if .NewEmail}} to {{.NewEmail}}{{end}}. Existing sessions were signed out for your security.

If you did not make this change, contact support immediately: {{.SupportURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "NewEmail", "required": false, "description": "New account email address"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'email_changed'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '84323622c8ac2fdf57735ba0ec984124';


-- login_alert: restore post-001352 content.
UPDATE email_templates
SET subject = $email$New sign-in to your {{.SiteName}} account$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>New sign-in to your {{.SiteName}} account</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">A new device or location signed in to your account.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#ffedd5;color:#c2410c;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Security</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">New sign-in detected</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">We noticed a sign-in to your {{.SiteName}} account from a device or location we have not seen before.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
{{if .DeviceInfo}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Device</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.DeviceInfo}}</span>
  </td>
</tr>{{end}}
{{if .Location}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Location</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.Location}}</span>
  </td>
</tr>{{end}}
{{if .IPAddress}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">IP address</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.IPAddress}}</span>
  </td>
</tr>{{end}}
{{if .Timestamp}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Time</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.Timestamp}}</span>
  </td>
</tr>{{end}}
</table>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#fef2f2;border:1px solid #fecaca;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#991b1b;font-size:13px;line-height:1.55;"><strong>Was this you?</strong> If yes, no action is needed. If not, secure your account immediately by changing your password and reviewing active sessions.</td>
  </tr>
</table>
<p style="margin:0;color:#64748b;font-size:13px;line-height:1.65;">If you need help securing your account, contact our support team as soon as possible.</p>
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}We noticed a new sign-in to your {{.SiteName}} account.

Device: {{.DeviceInfo}}
Location: {{.Location}}
IP address: {{.IPAddress}}
Time: {{.Timestamp}}

If this was not you, change your password immediately and contact support: {{.SupportURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "DeviceInfo", "required": true, "description": "Device or browser used for the sign-in"}, {"name": "IPAddress", "required": false, "description": "IP address observed for the sign-in"}, {"name": "Location", "required": false, "description": "Approximate sign-in location"}, {"name": "Timestamp", "required": true, "description": "Event timestamp"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'login_alert'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '86316edeed3c8aa0d929c4a829942caf';


-- notification: restore post-001352 content.
UPDATE email_templates
SET subject = $email${{.Title}}$email$,
    html_body = $email$<!DOCTYPE html>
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
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">You have a new notification.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#ccfbf1;color:#0f766e;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Notification</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">You have a new notification</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Here is the latest update from your {{.SiteName}} account.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-left:5px solid #0f766e;border-radius:12px;">
  <tr>
    <td style="padding:17px 18px;">
      {{if .TypeLabel}}<p style="margin:0 0 7px;color:#0f766e;font-size:11px;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">{{.TypeLabel}}</p>{{end}}
      <h3 style="margin:0 0 9px;color:#071a35;font-size:17px;line-height:1.35;font-weight:800;">{{.Title}}</h3>
      <p style="margin:0;color:#334155;font-size:14px;line-height:1.6;white-space:pre-wrap;">{{.Body}}</p>
    </td>
  </tr>
</table>

{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#0f766e;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">{{if .CTALabel}}{{.CTALabel}}{{else}}View details{{end}}</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{.Title}}

{{.Body}}{{if .ActionURL}}

{{if .CTALabel}}{{.CTALabel}}{{else}}View details{{end}}: {{.ActionURL}}{{end}}

Need help? {{.SupportURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": false, "description": "Brand name"}, {"name": "Title", "required": true, "description": "Notification title or subject line"}, {"name": "Body", "required": true, "description": "Notification body text"}, {"name": "TypeLabel", "required": false, "description": "Notification category label supplied by the notification pipeline"}, {"name": "ActionURL", "required": false, "description": "Primary action or deep-link URL"}, {"name": "CTALabel", "required": false, "description": "Primary button label supplied by the notification pipeline"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'notification'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '321e435ba9c24eda0f64c49e601ce5a7';


-- password_reset: restore post-001352 content.
UPDATE email_templates
SET subject = $email$Reset your {{.SiteName}} password$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Reset your {{.SiteName}} password</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your secure password reset link is inside.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#ffedd5;color:#c2410c;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Security</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Reset your password</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">We received a request to reset the password for your {{.SiteName}} account. Choose a new password using the secure button below. The link is valid for <strong>{{.Expiry}}</strong>.</p>
{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:26px 0;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#0f766e;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Reset password</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#fffbeb;border:1px solid #fde68a;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#92400e;font-size:13px;line-height:1.55;"><strong>Security check:</strong> if you did not request this reset, ignore this email. Your password will remain unchanged.</td>
  </tr>
</table>
<p style="margin:0 0 7px;color:#64748b;font-size:13px;">If the button does not work, copy and paste this link into your browser:</p>
<p style="margin:0;word-break:break-all;"><a href="{{.ActionURL}}" style="color:#0f766e;font-size:13px;text-decoration:underline;">{{.ActionURL}}</a></p>
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}We received a request to reset your {{.SiteName}} password.

Reset your password: {{.ActionURL}}

This link is valid for {{.Expiry}}. If you did not request this reset, ignore this email — your password will remain unchanged.$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "ActionURL", "required": true, "description": "Primary action or deep-link URL"}, {"name": "Expiry", "required": true, "description": "Human-readable action-link expiry duration"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'password_reset'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '9b7439bfbc9e2121acfdae408cac2cf9';


-- payment_failed: restore post-001352 content.
UPDATE email_templates
SET subject = $email$Payment to {{.SiteName}} was unsuccessful$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Payment to {{.SiteName}} was unsuccessful</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your payment did not complete.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#fee2e2;color:#b91c1c;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Payment</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">We could not complete your payment</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 20px;">
  <tr>
    <td align="center" style="padding:16px;border-radius:12px;background-color:#fef2f2;">
      <span style="display:inline-block;padding:7px 13px;border-radius:999px;background-color:#dc2626;color:#ffffff;font-size:12px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">Payment unsuccessful</span>
    </td>
  </tr>
</table>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Your payment to {{.SiteName}} did not complete. No successful charge was recorded for this attempt.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
{{if .Amount}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Amount</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.Amount}} {{.Currency}}</span>
  </td>
</tr>{{end}}
{{if .FailureReason}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Reason</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.FailureReason}}</span>
  </td>
</tr>{{end}}
</table>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#fffbeb;border:1px solid #fde68a;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#92400e;font-size:13px;line-height:1.55;">You can retry with a different payment method or contact your bank if the issue persists. If money was debited, it is usually reversed automatically by the payment provider.</td>
  </tr>
</table>
{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#dc2626;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Retry payment</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}Your payment to {{.SiteName}} did not complete.

Amount: {{.Amount}} {{.Currency}}
Reason: {{.FailureReason}}

Retry or update your payment method{{if .ActionURL}}: {{.ActionURL}}{{end}}. If money was debited, contact support: {{.SupportURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "ActionURL", "required": false, "description": "Primary action or deep-link URL"}, {"name": "Amount", "required": true, "description": "Payment amount in major currency units"}, {"name": "Currency", "required": true, "description": "ISO currency code"}, {"name": "FailureReason", "required": false, "description": "Human-readable payment failure reason"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'payment_failed'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'bcef27fa73e9229f3f0e1ce66534126d';


-- payment_receipt: restore post-001352 content.
UPDATE email_templates
SET subject = $email$Receipt from {{.SiteName}} — {{.Amount}} {{.Currency}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Receipt from {{.SiteName}} — {{.Amount}} {{.Currency}}</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your payment was successful — receipt inside.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#d1fae5;color:#059669;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Receipt</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Payment received</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Thank you — your payment to {{.SiteName}} was successful. Keep this receipt for your records.</p>
{{if .Amount}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#071a35;border-radius:14px;">
  <tr>
    <td align="center" style="padding:24px 20px;">
      <p style="margin:0 0 5px;color:#9fb0c7;font-size:11px;font-weight:800;letter-spacing:0.10em;text-transform:uppercase;">Amount paid</p>
      <p style="margin:0;color:#ffffff;font-size:34px;line-height:1.1;font-weight:800;letter-spacing:-0.03em;">{{.Amount}} {{.Currency}}</p>
    </td>
  </tr>
</table>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
{{if .Description}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Description</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.Description}}</span>
  </td>
</tr>{{end}}
{{if .TransactionID}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Transaction</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.TransactionID}}</span>
  </td>
</tr>{{end}}
{{if .PaymentMethod}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Method</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.PaymentMethod}}</span>
  </td>
</tr>{{end}}
</table>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#f0fdf4;border:1px solid #bbf7d0;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#166534;font-size:13px;line-height:1.55;">This is your payment receipt. If anything looks wrong, contact support and include the transaction reference above.</td>
  </tr>
</table>
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}Thank you — your payment to {{.SiteName}} was successful.

Amount: {{.Amount}} {{.Currency}}
Description: {{.Description}}
Transaction ID: {{.TransactionID}}
Payment method: {{.PaymentMethod}}

If anything looks wrong, contact support with the transaction reference.$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "Amount", "required": true, "description": "Payment amount in major currency units"}, {"name": "Currency", "required": true, "description": "ISO currency code"}, {"name": "Description", "required": true, "description": "Payment description"}, {"name": "TransactionID", "required": true, "description": "Payment transaction reference"}, {"name": "PaymentMethod", "required": true, "description": "Payment method or provider"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'payment_receipt'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '57350e48f7ffc7024b06634e539d9c01';


-- subscription_cancelled: restore post-001352 content.
UPDATE email_templates
SET subject = $email$Your {{.SiteName}} subscription has been cancelled$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Your {{.SiteName}} subscription has been cancelled</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your subscription cancellation is confirmed.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#e2e8f0;color:#475569;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Subscription</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your subscription has ended</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Your <strong>{{.PlanName}}</strong> subscription on {{.SiteName}} has been cancelled.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
{{if .PlanName}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Plan</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.PlanName}}</span>
  </td>
</tr>{{end}}
{{if .AccessUntil}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Access until</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.AccessUntil}}</span>
  </td>
</tr>{{end}}
</table>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#eff6ff;border:1px solid #bfdbfe;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#1e40af;font-size:13px;line-height:1.55;">You can continue using the free features of {{.SiteName}}. If this cancellation was unexpected, contact support.</td>
  </tr>
</table>
{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#0f766e;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">View plans</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}Your {{.PlanName}} subscription on {{.SiteName}} has been cancelled.

Access until: {{.AccessUntil}}
{{if .ActionURL}}View plans: {{.ActionURL}}{{end}}

If this was unexpected, contact support: {{.SupportURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "ActionURL", "required": false, "description": "Primary action or deep-link URL"}, {"name": "PlanName", "required": true, "description": "Subscription plan name"}, {"name": "AccessUntil", "required": false, "description": "Date through which subscription access remains available"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'subscription_cancelled'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '885629d70a864c3a7b4da336537eab9a';


-- subscription_created: restore post-001352 content.
UPDATE email_templates
SET subject = $email$Your {{.SiteName}} subscription is active$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Your {{.SiteName}} subscription is active</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your premium features are now active.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#d1fae5;color:#059669;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Subscription</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your subscription is active</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 20px;">
  <tr>
    <td align="center" style="padding:16px;border-radius:12px;background-color:#ecfdf5;">
      <span style="display:inline-block;padding:7px 13px;border-radius:999px;background-color:#059669;color:#ffffff;font-size:12px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">Subscription active</span>
    </td>
  </tr>
</table>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Welcome to <strong>{{.PlanName}}</strong>. Your premium features are now available on {{.SiteName}}.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
{{if .PlanName}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Plan</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.PlanName}}</span>
  </td>
</tr>{{end}}
{{if .NextBillingDate}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Next billing date</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.NextBillingDate}}</span>
  </td>
</tr>{{end}}
</table>
{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:26px 0;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#0f766e;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Manage subscription</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
<p style="margin:12px 0 0;color:#64748b;font-size:13px;line-height:1.55;">You can review billing details, invoices, and cancellation options at any time.</p>
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}Your {{.PlanName}} subscription on {{.SiteName}} is active.

Next billing date: {{.NextBillingDate}}
{{if .ActionURL}}Manage subscription: {{.ActionURL}}{{end}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "ActionURL", "required": false, "description": "Primary action or deep-link URL"}, {"name": "PlanName", "required": true, "description": "Subscription plan name"}, {"name": "NextBillingDate", "required": false, "description": "Next scheduled billing date"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'subscription_created'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '59d17fe600cb86365baaae99ffb0c9e0';


-- subscription_expiring: restore post-001352 content.
UPDATE email_templates
SET subject = $email$Your {{.SiteName}} subscription expires soon$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Your {{.SiteName}} subscription expires soon</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your subscription will not renew automatically.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#fef3c7;color:#b45309;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Subscription</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your subscription is ending soon</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 20px;">
  <tr>
    <td align="center" style="padding:16px;border-radius:12px;background-color:#fffbeb;">
      <span style="display:inline-block;padding:7px 13px;border-radius:999px;background-color:#d97706;color:#ffffff;font-size:12px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">Renewal stopped</span>
    </td>
  </tr>
</table>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Your <strong>{{.PlanName}}</strong> subscription will not renew automatically. You will keep access until the end of the current paid period.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
{{if .PlanName}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Plan</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.PlanName}}</span>
  </td>
</tr>{{end}}
{{if .ExpiryDate}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Access ends</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.ExpiryDate}}</span>
  </td>
</tr>{{end}}
</table>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#fffbeb;border:1px solid #fde68a;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#92400e;font-size:13px;line-height:1.55;">Want to keep premium access? Reactivate your subscription before the access end date.</td>
  </tr>
</table>
{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#d97706;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Review subscription</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}Your {{.PlanName}} subscription on {{.SiteName}} will not renew automatically.

Access ends: {{.ExpiryDate}}
{{if .ActionURL}}Review subscription: {{.ActionURL}}{{end}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "ActionURL", "required": false, "description": "Primary action or deep-link URL"}, {"name": "PlanName", "required": true, "description": "Subscription plan name"}, {"name": "ExpiryDate", "required": false, "description": "Subscription access end date"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'subscription_expiring'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '4b6763a6f604c2c7819d4159cfa1f344';


-- verification_review: restore post-001352 content.
UPDATE email_templates
SET subject = $email$Your {{.SiteName}} verification request was {{.Status}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Your {{.SiteName}} verification request was {{.Status}}</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">The review of your verification request is complete.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#dbeafe;color:#2563eb;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Verification</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your verification request was reviewed</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Our review team completed the review of your verification request.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
{{if .Status}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Decision</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.Status}}</span>
  </td>
</tr>{{end}}
</table>
{{if .Note}}<p style="margin:0 0 8px;color:#64748b;font-size:13px;"><strong>Reviewer note:</strong></p><table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#f8fafc;border-left:4px solid #2563eb;border-radius:10px;"><tr><td style="padding:15px 17px;color:#334155;font-size:14px;line-height:1.6;white-space:pre-wrap;">{{.Note}}</td></tr></table>{{end}}
{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#2563eb;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Review details</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
          </td>
        </tr>
        <tr>
          <td align="center" style="background-color:#071a35;padding:28px 32px;">
            {{if .LogoDarkURL}}<img src="{{.LogoDarkURL}}" alt="{{.SiteName}}" width="118" height="39" style="display:block;width:118px;max-width:118px;height:auto;margin:0 auto 10px;border:0;outline:none;text-decoration:none;" />{{else}}<div style="color:#ffffff;font-size:18px;font-weight:800;letter-spacing:-0.02em;margin-bottom:6px;">{{.SiteName}}</div>{{end}}
            <p style="margin:0 0 14px;color:#67e8f9;font-size:12px;line-height:1.4;font-weight:700;letter-spacing:0.08em;text-transform:uppercase;">Plan. Move. Thrive.</p>
            <p style="margin:0 0 14px;color:#9fb0c7;font-size:12px;line-height:1.55;">Tools, community, and trusted guidance for every stage of your relocation journey.</p>
            <p style="margin:0;color:#cbd5e1;font-size:12px;line-height:1.6;">
              {{if .SiteURL}}<a href="{{.SiteURL}}" style="color:#ffffff;text-decoration:none;font-weight:700;">Visit {{.SiteName}}</a>{{end}}
              {{if and .SiteURL .SupportURL}}<span style="color:#47607f;">&nbsp;&nbsp;&bull;&nbsp;&nbsp;</span>{{end}}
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
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}Your {{.SiteName}} verification request was reviewed.

Decision: {{.Status}}
{{if .Note}}Reviewer note: {{.Note}}
{{end}}{{if .ActionURL}}Review details: {{.ActionURL}}{{end}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "ActionURL", "required": false, "description": "Primary action or deep-link URL"}, {"name": "Status", "required": true, "description": "Verification review decision"}, {"name": "Note", "required": false, "description": "Reviewer note"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'verification_review'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '12e8541eb62b29cd76db7bd2b47a7788';
