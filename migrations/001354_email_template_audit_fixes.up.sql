-- 001354 — email template audit fixes (ADR-055 follow-up).
--
-- Applies the email feature audit corrections to the stock 2026 templates:
--   • appeal_resolved subject drops the admin-inbox [brand] prefix (the
--     recipient is the appellant, not a moderator).
--   • community_digest subject/heading render {{.CadenceLabel}} so monthly
--     editions no longer mail a "Weekly" subject.
--   • course_completed guards CourseName end-to-end — the producer cannot
--     supply it when the track row is gone at completion time.
--   • payment_receipt/payment_failed drop the trailing ISO code after
--     {{.Amount}} (amounts now arrive display-formatted, "NGN 2,500.00").
--   • login_alert gains a "Review account security" CTA, email_changed a
--     "Contact support" CTA, payment_receipt a "View billing details" CTA.
--   • notification/broadcast/calendar_reminder/academy_* drop the in-card
--     category eyebrow that duplicated the header pill verbatim.
--   • CTA colors align with each template's accent (password_reset orange,
--     subscription_created green, certificate_issued deep violet,
--     subscription_cancelled slate).
--   • plain_text_body conditional rows now mirror the html guards so
--     optional producer keys (geoip location, payment method, failure
--     reason, expiry dates) never render "<no value>" or dangling labels.
--   • verification_review copy de-duplicated ("finished reviewing") and
--     its CTA reads "View details".
--
-- Rows are replaced only when their complete template tuple still matches
-- the stock post-001352 fingerprint — admin-customized rows are untouched
-- (same guard pattern as 001352).

-- academy_course_approved: audit-pass refresh, untouched stock rows only.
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
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '42e260632c5a0b85fd9b1c910b158556';


-- academy_instructor_approved: audit-pass refresh, untouched stock rows only.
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
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '72e11326f6df303a70343ad2f079c29d';


-- appeal_resolved: audit-pass refresh, untouched stock rows only.
UPDATE email_templates
SET subject = $email$Your {{.SiteName}} appeal has been reviewed$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Your {{.SiteName}} appeal has been reviewed</title>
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

{{if .Outcome}}Outcome: {{.Outcome}}
{{end}}{{if .ResolutionNote}}Reviewer note: {{.ResolutionNote}}{{end}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "Outcome", "required": true, "description": "Appeal outcome"}, {"name": "ResolutionNote", "required": false, "description": "Reviewer resolution note"}, {"name": "SubjectLabel", "required": false, "description": "Human-readable subject of the appeal"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'appeal_resolved'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '3c2326913acfce0f3b9a7316f48839b8';


-- broadcast: audit-pass refresh, untouched stock rows only.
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
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '9b963347c6d1063dfc7a9ab43ac305a9';


-- calendar_reminder: audit-pass refresh, untouched stock rows only.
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
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '059038f31ac73b3cad8d4646eeadb402';


-- certificate_issued: audit-pass refresh, untouched stock rows only.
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
          <td style="background-color:#6d28d9;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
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

{{end}}Your certificate{{if .CourseName}} for {{.CourseName}}{{end}} is ready.

{{if .CertificateURL}}View certificate: {{.CertificateURL}}{{end}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "CourseName", "required": true, "description": "Course or learning track title"}, {"name": "CertificateURL", "required": true, "description": "Certificate viewer/download URL"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'certificate_issued'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '44449654915c1345879713079b31d8b1';


-- community_digest: audit-pass refresh, untouched stock rows only.
UPDATE email_templates
SET subject = $email${{.CadenceLabel}} Community Digest — {{.SiteName}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>{{.CadenceLabel}} Community Digest — {{.SiteName}}</title>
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
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">{{.CadenceLabel}} Community Digest</h2>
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
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "DigestContent", "required": true, "description": "Pre-rendered digest items or sections"}, {"name": "CadenceLabel", "required": true, "description": "Edition cadence label — Weekly or Monthly"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'community_digest'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'aa8ad9038b4a27637714d7f78b5de536';


-- course_completed: audit-pass refresh, untouched stock rows only.
UPDATE email_templates
SET subject = $email${{if .CourseName}}You completed {{.CourseName}}!{{else}}You completed a course!{{end}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>{{if .CourseName}}You completed {{.CourseName}}!{{else}}You completed a course!{{end}}</title>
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
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Congratulations — you completed {{if .CourseName}}<strong>{{.CourseName}}</strong>{{else}}a course{{end}}. That is real progress toward your next chapter.</p>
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

{{end}}Congratulations — you completed {{if .CourseName}}{{.CourseName}}{{else}}a course{{end}}.

{{if .ActionURL}}Continue learning: {{.ActionURL}}{{end}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "ActionURL", "required": false, "description": "Primary action or deep-link URL"}, {"name": "CourseName", "required": true, "description": "Course or learning track title"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'course_completed'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '62d32383103a9772a134d786fff3f12d';


-- email_changed: audit-pass refresh, untouched stock rows only.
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
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:22px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#c2410c;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.SupportURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Contact support</a>
          </td>
        </tr>
      </table>
    </td>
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
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'b6b4f1f662ab3485bb76672505bd764c';


-- login_alert: audit-pass refresh, untouched stock rows only.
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
{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:22px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#c2410c;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Review account security</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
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

{{if .DeviceInfo}}Device: {{.DeviceInfo}}
{{end}}{{if .Location}}Location: {{.Location}}
{{end}}{{if .IPAddress}}IP address: {{.IPAddress}}
{{end}}Time: {{.Timestamp}}

If this was not you, change your password immediately.{{if .ActionURL}}

Review your account security: {{.ActionURL}}{{end}}

Need help? Contact support: {{.SupportURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "DeviceInfo", "required": true, "description": "Device or browser used for the sign-in"}, {"name": "IPAddress", "required": false, "description": "IP address observed for the sign-in"}, {"name": "Location", "required": false, "description": "Approximate sign-in location"}, {"name": "Timestamp", "required": true, "description": "Event timestamp"}, {"name": "ActionURL", "required": false, "description": "Account security settings URL"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'login_alert'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '372b8ebf0f2b5a28070b1eaa05ecdb15';


-- notification: audit-pass refresh, untouched stock rows only.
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
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '3344d2216bfed86117b2e3f257e5c98d';


-- password_reset: audit-pass refresh, untouched stock rows only.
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
          <td style="background-color:#c2410c;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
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
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '3e04a5e18fccee1eaf388caa6782839a';


-- payment_failed: audit-pass refresh, untouched stock rows only.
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
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.Amount}}</span>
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

{{if .Amount}}Amount: {{.Amount}}
{{end}}{{if .FailureReason}}Reason: {{.FailureReason}}
{{end}}
Retry or update your payment method{{if .ActionURL}}: {{.ActionURL}}{{end}}. If money was debited, contact support: {{.SupportURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "ActionURL", "required": false, "description": "Primary action or deep-link URL"}, {"name": "Amount", "required": true, "description": "Display-formatted payment amount including ISO currency code"}, {"name": "FailureReason", "required": false, "description": "Human-readable payment failure reason"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'payment_failed'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'ba3d2390ddf33d1d9f7df3ce71720289';


-- payment_receipt: audit-pass refresh, untouched stock rows only.
UPDATE email_templates
SET subject = $email$Receipt from {{.SiteName}} — {{.Amount}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Receipt from {{.SiteName}} — {{.Amount}}</title>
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
      <p style="margin:0;color:#ffffff;font-size:34px;line-height:1.1;font-weight:800;letter-spacing:-0.03em;">{{.Amount}}</p>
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
{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:22px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#059669;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">View billing details</a>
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

{{end}}Thank you — your payment to {{.SiteName}} was successful.

Amount: {{.Amount}}
{{if .Description}}Description: {{.Description}}
{{end}}Transaction ID: {{.TransactionID}}
{{if .PaymentMethod}}Payment method: {{.PaymentMethod}}
{{end}}
If anything looks wrong, contact support with the transaction reference.

{{if .ActionURL}}View billing details: {{.ActionURL}}{{end}}
$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "Amount", "required": true, "description": "Display-formatted payment amount including ISO currency code (e.g. NGN 2,500.00)"}, {"name": "Description", "required": true, "description": "Payment description"}, {"name": "TransactionID", "required": true, "description": "Payment transaction reference"}, {"name": "PaymentMethod", "required": true, "description": "Payment method or provider"}, {"name": "ActionURL", "required": false, "description": "Billing management URL"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'payment_receipt'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'aa3978476d2a104af2302b59100360b7';


-- subscription_cancelled: audit-pass refresh, untouched stock rows only.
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
          <td style="background-color:#475569;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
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

{{if .AccessUntil}}Access until: {{.AccessUntil}}{{end}}
{{if .ActionURL}}View plans: {{.ActionURL}}{{end}}

If this was unexpected, contact support: {{.SupportURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "ActionURL", "required": false, "description": "Primary action or deep-link URL"}, {"name": "PlanName", "required": true, "description": "Subscription plan name"}, {"name": "AccessUntil", "required": false, "description": "Date through which subscription access remains available"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'subscription_cancelled'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'c585a97b4691470183af7a77c0910701';


-- subscription_created: audit-pass refresh, untouched stock rows only.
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
          <td style="background-color:#059669;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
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
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'f55b3a79ddaeb9d6a7df988472a9e510';


-- subscription_expiring: audit-pass refresh, untouched stock rows only.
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

{{if .ExpiryDate}}Access ends: {{.ExpiryDate}}{{end}}
{{if .ActionURL}}Review subscription: {{.ActionURL}}{{end}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "ActionURL", "required": false, "description": "Primary action or deep-link URL"}, {"name": "PlanName", "required": true, "description": "Subscription plan name"}, {"name": "ExpiryDate", "required": false, "description": "Subscription access end date"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'subscription_expiring'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '01ac99b352c465466230be2a0a7afdea';


-- verification_review: audit-pass refresh, untouched stock rows only.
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
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Our team has finished reviewing your verification request.</p>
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
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">View details</a>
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
{{end}}{{if .ActionURL}}View details: {{.ActionURL}}{{end}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name or username"}, {"name": "ActionURL", "required": false, "description": "Primary action or deep-link URL"}, {"name": "Status", "required": true, "description": "Verification review decision"}, {"name": "Note", "required": false, "description": "Reviewer note"}, {"name": "SiteURL", "required": false, "description": "Canonical site base URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}, {"name": "LogoURL", "required": false, "description": "Dark-on-light horizontal wordmark URL for the white email header"}, {"name": "LogoDarkURL", "required": false, "description": "White horizontal wordmark URL for the dark email footer"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'verification_review'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'f4ce09b1aa863d60d93e66419ba1f3b9';
