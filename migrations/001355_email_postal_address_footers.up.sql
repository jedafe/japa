-- 001355 — CAN-SPAM sender postal address in email footers.
--
-- Seeds the operator-configurable sender postal address setting and
-- extends all 45 stock template footers with a guarded {{.PostalAddress}}
-- line in the legal fine print below the footer card — rendered escaped,
-- omitted entirely when the setting is empty. Plain-text alternatives
-- gain the same guarded block so multipart recipients see the address
-- regardless of which part they read.
--
-- Ref: conventions/system-settings-catalog.md (appearance.email_postal_address),
--      .jeos/audit/email-audit.md (postal-address open item).
--
-- Rows are replaced only when their complete template tuple still matches
-- the stock post-001354 fingerprint — admin-customized rows are untouched
-- (same guard pattern as 001352/001354).

-- Seed the settings key so operators can discover and edit it; empty
-- value means "omit the line" (the compliant state requires the operator
-- to supply the real business address).
INSERT INTO system_settings (key, value) VALUES
    ('appearance.email_postal_address', '""')
ON CONFLICT (key) DO NOTHING;

-- academy_course_approved: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

Need help? {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'academy_course_approved'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '70b703411a7b42b1687bfcbca0d8bc3c';


-- academy_instructor_approved: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

Need help? {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'academy_instructor_approved'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '8bc9a5b2b2d56dbaf4071f70e5c095b9';


-- account_deletion_confirmed: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email$Your {{.SiteName}} account has been deleted$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Your {{.SiteName}} account has been deleted</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your account deletion request has been confirmed.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#e2e8f0;color:#475569;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Account</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your account deletion is confirmed</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Your {{.SiteName}} account deletion request has been confirmed. Personal data covered by the deletion request will be removed or anonymized according to our data retention and legal obligations.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#eff6ff;border:1px solid #bfdbfe;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#1e40af;font-size:13px;line-height:1.55;">Some information may be retained where required for fraud prevention, accounting, security, or legal compliance. Any retained data is limited to those purposes.</td>
  </tr>
</table>
<p style="margin:0;color:#334155;font-size:15px;line-height:1.65;">Thank you for the time you spent with the community. If this action was not expected, contact support immediately.</p>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}Your {{.SiteName}} account deletion request has been confirmed. Personal data covered by the request will be removed or anonymized according to retention and legal obligations.

If this was not expected, contact support immediately: {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'account_deletion_confirmed'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '2ef3cfac135b128d1d25f28b6dc3f171';


-- admin_appeal_submitted: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email$[{{.SiteName}}] Moderation appeal from {{.AppellantUsername}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>[{{.SiteName}}] Moderation appeal from {{.AppellantUsername}}</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">A moderation appeal is waiting for review.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#e0e7ff;color:#4f46e5;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Moderation</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">New moderation appeal</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">A user submitted an appeal for moderator review.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
{{if .AppellantUsername}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Appellant</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.AppellantUsername}}</span>
  </td>
</tr>{{end}}
{{if .ActionType}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Action type</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.ActionType}}</span>
  </td>
</tr>{{end}}
{{if .AppealID}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Appeal ID</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.AppealID}}</span>
  </td>
</tr>{{end}}
</table>
<p style="margin:0 0 8px;color:#64748b;font-size:13px;line-height:1.65;"><strong>Reason provided:</strong></p>
{{if .Reason}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#f8fafc;border-left:4px solid #4f46e5;border-radius:10px;">
  <tr><td style="padding:15px 17px;color:#334155;font-size:14px;line-height:1.6;white-space:pre-wrap;">{{.Reason}}</td></tr>
</table>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#eff6ff;border:1px solid #bfdbfe;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#1e40af;font-size:13px;line-height:1.55;">Please review the appeal in the moderation queue and record the outcome with a clear resolution note.</td>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$A moderation appeal was submitted on {{.SiteName}}.

Appellant: {{.AppellantUsername}}
Action type: {{.ActionType}}
Appeal ID: {{.AppealID}}

Reason:
{{.Reason}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'admin_appeal_submitted'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'f787f81860a26078c343aaee4c18d9c1';


-- admin_content_reported: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email$[{{.SiteName}}] Content reported by {{.ReporterUsername}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>[{{.SiteName}}] Content reported by {{.ReporterUsername}}</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">A report is waiting in the moderation queue.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#e0e7ff;color:#4f46e5;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Moderation</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">New content report</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">A community member submitted a report that needs moderator review.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
{{if .ReporterUsername}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Reporter</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.ReporterUsername}}</span>
  </td>
</tr>{{end}}
{{if .EntityType}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Entity type</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.EntityType}}</span>
  </td>
</tr>{{end}}
{{if .Reason}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Reason</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.Reason}}</span>
  </td>
</tr>{{end}}
{{if .ReportID}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Report ID</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.ReportID}}</span>
  </td>
</tr>{{end}}
</table>
{{if .ContentURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#4f46e5;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ContentURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Open review queue</a>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$A new content report needs review on {{.SiteName}}.

Reporter: {{.ReporterUsername}}
Entity type: {{.EntityType}}
Reason: {{.Reason}}
Report ID: {{.ReportID}}
{{if .ContentURL}}Review: {{.ContentURL}}{{end}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'admin_content_reported'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '6a94696d96717219e9c04ca165457218';


-- admin_new_user: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email$[{{.SiteName}}] New user registered: {{.NewUsername}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>[{{.SiteName}}] New user registered: {{.NewUsername}}</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">A new account was created.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#e0e7ff;color:#4f46e5;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Admin</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">New user registered</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">A new account was created on {{.SiteName}}.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
{{if .NewUsername}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Username</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.NewUsername}}</span>
  </td>
</tr>{{end}}
{{if .NewEmail}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Email</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.NewEmail}}</span>
  </td>
</tr>{{end}}
{{if .Timestamp}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Registered</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.Timestamp}}</span>
  </td>
</tr>{{end}}
</table>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#eff6ff;border:1px solid #bfdbfe;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#1e40af;font-size:13px;line-height:1.55;">This alert is sent to administrators with the user review permission for visibility and abuse prevention.</td>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$A new user registered on {{.SiteName}}.

Username: {{.NewUsername}}
Email: {{.NewEmail}}
Registered: {{.Timestamp}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'admin_new_user'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '3541775d1eccd6d16295b315cc4f2aeb';


-- appeal_resolved: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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
{{end}}{{if .ResolutionNote}}Reviewer note: {{.ResolutionNote}}{{end}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'appeal_resolved'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '59039755736b83cca54fceeffe498e8d';


-- broadcast: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

Need help? {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'broadcast'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'a3db24ae2948063fe4f93b3e2e87949d';


-- calendar_reminder: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

Need help? {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'calendar_reminder'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'aea2a76586a7c89cb1404dbe7dd945fe';


-- certificate_issued: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

{{if .CertificateURL}}View certificate: {{.CertificateURL}}{{end}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'certificate_issued'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '937cc48268c6df0fc47841deadfd97b9';


-- community_digest: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Weekly Community Digest — {{.SiteName}}

{{if .SiteURL}}Explore the community: {{.SiteURL}}{{end}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'community_digest'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'fabb409591fd7dc01a277355dfe65c66';


-- course_completed: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

{{if .ActionURL}}Continue learning: {{.ActionURL}}{{end}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'course_completed'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '455a6c5c7ea2a7ff521a9af9f0cddd90';


-- daily_digest: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email$Your daily {{.SiteName}} digest$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Your daily {{.SiteName}} digest</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Today’s community highlights are inside.</div>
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
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your daily digest</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Here are the latest conversations, resources, and opportunities selected for you today.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
  <tr><td style="padding:18px;color:#334155;font-size:14px;line-height:1.7;">{{.DigestContent}}</td></tr>
</table>
{{if .SiteURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;"><tr><td align="center"><table role="presentation" cellpadding="0" cellspacing="0"><tr><td style="background-color:#0f766e;border-radius:10px;"><a href="{{.SiteURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Open {{.SiteName}}</a></td></tr></table></td></tr></table>{{end}}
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}Here is your daily {{.SiteName}} digest.

{{if .SiteURL}}Open {{.SiteName}}: {{.SiteURL}}{{end}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'daily_digest'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '23f59fc3f448332f1885284e21d7c284';


-- email_changed: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

If you did not make this change, contact support immediately: {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'email_changed'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '84323622c8ac2fdf57735ba0ec984124';


-- email_verification: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email$Verify your email for {{.SiteName}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Verify your email for {{.SiteName}}</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Confirm your email address to finish securing your account.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#ccfbf1;color:#0f766e;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Verify</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Verify your email address</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Welcome to {{.SiteName}}. Confirming your email secures your account and unlocks the community, learning, planning, and marketplace features available to you.</p>
{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:26px 0;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#0f766e;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Verify email address</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#f0fdfa;border:1px solid #99f6e4;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#115e59;font-size:13px;line-height:1.55;">This verification link is valid for <strong>{{.Expiry}}</strong>. If you did not create an account, you can safely ignore this email.</td>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}Welcome to {{.SiteName}}. Verify your email address to secure your account and unlock every feature.

Verify email: {{.ActionURL}}

This link is valid for {{.Expiry}}. If you did not create an account, ignore this email.
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'email_verification'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '194536e6d515e5ea2de0d8709229db8d';


-- login_alert: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

Need help? Contact support: {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'login_alert'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '86316edeed3c8aa0d929c4a829942caf';


-- newsletter: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email${{.Subject}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>{{.Subject}}</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">{{.Subject}}</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#ccfbf1;color:#0f766e;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Newsletter</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">{{.Subject}}</h2>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;">
  <tr><td style="color:#334155;font-size:15px;line-height:1.75;">{{.Content}}</td></tr>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{.Subject}}

You are receiving this newsletter because you subscribed to updates from {{.SiteName}}.
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'newsletter'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '2d48db9433ad557cd701a5916ef8cf4a';


-- newsletter_confirm: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email$Confirm your {{.SiteName}} newsletter subscription$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Confirm your {{.SiteName}} newsletter subscription</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">One click confirms your newsletter subscription.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#ccfbf1;color:#0f766e;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Newsletter</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Confirm your subscription</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">You are one step away from receiving practical relocation intelligence, community highlights, and new resources from {{.SiteName}}.</p>
{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:26px 0;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#0f766e;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Confirm subscription</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#f0fdfa;border:1px solid #99f6e4;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#115e59;font-size:13px;line-height:1.55;">This confirmation link is valid for <strong>{{.Expiry}}</strong>. If you did not request this subscription, you can safely ignore this email — no subscription will be activated.</td>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Confirm your {{.SiteName}} newsletter subscription.

Confirm: {{.ActionURL}}

This link is valid for {{.Expiry}}. If you did not request this, ignore this email.
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'newsletter_confirm'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'd01b8f5314026250f109d8beed98bbdf';


-- notification: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

Need help? {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'notification'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '321e435ba9c24eda0f64c49e601ce5a7';


-- organization_invitation: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email$You have been invited to join {{.OrgName}} on {{.SiteName}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>You have been invited to join {{.OrgName}} on {{.SiteName}}</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">You have been invited to join an organization.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#ccfbf1;color:#0f766e;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Invitation</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">You are invited</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;"><strong>{{.OrgName}}</strong> invited you to join their organization on {{.SiteName}}{{if .Role}} as a <strong>{{.Role}}</strong>{{end}}.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f0fdfa;border:1px solid #99f6e4;border-radius:14px;">
  <tr>
    <td align="center" style="padding:22px 18px;">
      <p style="margin:0 0 6px;color:#0f766e;font-size:11px;font-weight:800;letter-spacing:0.10em;text-transform:uppercase;">Organization invitation</p>
      <p style="margin:0;color:#071a35;font-size:21px;line-height:1.3;font-weight:800;">{{.OrgName}}</p>
      {{if .Role}}<p style="margin:7px 0 0;color:#115e59;font-size:13px;">Role: <strong>{{.Role}}</strong></p>{{end}}
    </td>
  </tr>
</table>
{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:26px 0;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#0f766e;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Accept invitation</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#eff6ff;border:1px solid #bfdbfe;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#1e40af;font-size:13px;line-height:1.55;">If you did not expect this invitation, you can safely ignore this email.</td>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}{{.OrgName}} invited you to join their organization on {{.SiteName}}{{if .Role}} as a {{.Role}}{{end}}.

Accept invitation: {{.ActionURL}}

If you did not expect this invitation, ignore this email.
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'organization_invitation'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'c7a45d1f45e2a48308c6cf5354dcb154';


-- org_verification_granted: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email${{.OrgName}} has been verified on {{.SiteName}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>{{.OrgName}} has been verified on {{.SiteName}}</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your organization verification badge is live.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#d1fae5;color:#059669;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Verified</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your organization is verified</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 20px;">
  <tr>
    <td align="center" style="padding:16px;border-radius:12px;background-color:#ecfdf5;">
      <span style="display:inline-block;padding:7px 13px;border-radius:999px;background-color:#059669;color:#ffffff;font-size:12px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">Verified organization</span>
    </td>
  </tr>
</table>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;"><strong>{{.OrgName}}</strong> has been verified on {{.SiteName}}. The verification badge is now shown publicly on the organization profile.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#f0fdf4;border:1px solid #bbf7d0;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#166534;font-size:13px;line-height:1.55;">Verification helps members trust your organization when they discover your services, opportunities, and community presence.</td>
  </tr>
</table>
{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#059669;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">View organization</a>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}{{.OrgName}} has been verified on {{.SiteName}}. The badge is now shown publicly.
{{if .ActionURL}}View organization: {{.ActionURL}}{{end}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'org_verification_granted'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '0663123123d5ea1b3308840468a246dd';


-- password_reset: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

This link is valid for {{.Expiry}}. If you did not request this reset, ignore this email — your password will remain unchanged.
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'password_reset'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '9b7439bfbc9e2121acfdae408cac2cf9';


-- payment_failed: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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
Retry or update your payment method{{if .ActionURL}}: {{.ActionURL}}{{end}}. If money was debited, contact support: {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'payment_failed'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'bcef27fa73e9229f3f0e1ce66534126d';


-- payment_receipt: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'payment_receipt'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '57350e48f7ffc7024b06634e539d9c01';


-- service_booking_cancelled: footer gains the guarded postal-address line.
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
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">This booking was cancelled.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#fee2e2;color:#dc2626;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Booking</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">This booking was cancelled</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">The service booking was cancelled. Review the cancellation details below.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-left:5px solid #dc2626;border-radius:12px;">
  <tr>
    <td style="padding:17px 18px;">
      {{if .TypeLabel}}<p style="margin:0 0 7px;color:#dc2626;font-size:11px;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">{{.TypeLabel}}</p>{{end}}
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
          <td style="background-color:#dc2626;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

Need help? {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'service_booking_cancelled'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'b758f99010ad3f01ade9f83dce456386';


-- service_booking_confirmed: footer gains the guarded postal-address line.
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
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your booking is confirmed.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#d1fae5;color:#059669;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Booking</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your booking is confirmed</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">The provider confirmed this service booking. Review the details and next steps below.</p>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

Need help? {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'service_booking_confirmed'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '4d3220f89079ffaaaa7b4de8cd84e0c3';


-- service_booking_declined: footer gains the guarded postal-address line.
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
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">This booking was declined.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#fee2e2;color:#dc2626;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Booking</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">This booking was declined</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">The booking could not be accepted. Review the provider response and any available next steps below.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-left:5px solid #dc2626;border-radius:12px;">
  <tr>
    <td style="padding:17px 18px;">
      {{if .TypeLabel}}<p style="margin:0 0 7px;color:#dc2626;font-size:11px;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">{{.TypeLabel}}</p>{{end}}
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
          <td style="background-color:#dc2626;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

Need help? {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'service_booking_declined'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '8aedb0934e3ce7ebd7559090860621a8';


-- service_booking_disputed: footer gains the guarded postal-address line.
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
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">A booking dispute needs attention.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#fef3c7;color:#d97706;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Booking</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">A booking dispute needs attention</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">A problem was reported on this service booking. Review the dispute details carefully.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-left:5px solid #d97706;border-radius:12px;">
  <tr>
    <td style="padding:17px 18px;">
      {{if .TypeLabel}}<p style="margin:0 0 7px;color:#d97706;font-size:11px;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">{{.TypeLabel}}</p>{{end}}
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
          <td style="background-color:#d97706;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

Need help? {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'service_booking_disputed'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '65aa5ae790ae2f96029cb7fdd6c7bc46';


-- service_booking_fulfilled: footer gains the guarded postal-address line.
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
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">This booking is complete.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#d1fae5;color:#059669;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Booking</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">This booking is complete</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">The service booking has been marked fulfilled. Review the completion details below.</p>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

Need help? {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'service_booking_fulfilled'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '73745969e3486386b10ccf06988864e3';


-- service_booking_new: footer gains the guarded postal-address line.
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
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">A new booking needs your response.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#dbeafe;color:#2563eb;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Booking</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">A new booking needs your response</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">A service request is waiting in your inbox. Review the details and respond before the service-level window closes.</p>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

Need help? {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'service_booking_new'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'eccf7b201336b00061a3492150c4cf1f';


-- service_booking_reminder: footer gains the guarded postal-address line.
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
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">A booking response is due soon.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#fef3c7;color:#d97706;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Booking</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">A booking response is due soon</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">This service booking is waiting for a response and its response window is closing.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-left:5px solid #d97706;border-radius:12px;">
  <tr>
    <td style="padding:17px 18px;">
      {{if .TypeLabel}}<p style="margin:0 0 7px;color:#d97706;font-size:11px;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">{{.TypeLabel}}</p>{{end}}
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
          <td style="background-color:#d97706;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

Need help? {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'service_booking_reminder'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '9dfcac25e3e4c47821ff5cf6196680ea';


-- space_verification_granted: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email${{.SpaceName}} has been verified on {{.SiteName}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>{{.SpaceName}} has been verified on {{.SiteName}}</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your space verification badge is live.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#d1fae5;color:#059669;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Verified</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your space is verified</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 20px;">
  <tr>
    <td align="center" style="padding:16px;border-radius:12px;background-color:#ecfdf5;">
      <span style="display:inline-block;padding:7px 13px;border-radius:999px;background-color:#059669;color:#ffffff;font-size:12px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">Verified space</span>
    </td>
  </tr>
</table>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;"><strong>{{.SpaceName}}</strong> has been verified on {{.SiteName}}. The verification badge is now shown publicly on the space.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#f0fdf4;border:1px solid #bbf7d0;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#166534;font-size:13px;line-height:1.55;">Verified spaces help members identify trusted destination and community resources.</td>
  </tr>
</table>
{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#059669;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">View space</a>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}{{.SpaceName}} has been verified on {{.SiteName}}. The badge is now shown publicly.
{{if .ActionURL}}View space: {{.ActionURL}}{{end}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'space_verification_granted'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '8691f78b1a9a2cb13db1ac0b830c853a';


-- space_verification_revoked: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email$Verification removed from {{.SpaceName}} on {{.SiteName}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Verification removed from {{.SpaceName}} on {{.SiteName}}</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your space verification status changed.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#fef3c7;color:#b45309;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Verification</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Space verification changed</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 20px;">
  <tr>
    <td align="center" style="padding:16px;border-radius:12px;background-color:#fffbeb;">
      <span style="display:inline-block;padding:7px 13px;border-radius:999px;background-color:#d97706;color:#ffffff;font-size:12px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">Verification removed</span>
    </td>
  </tr>
</table>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">The verification badge has been removed from <strong>{{.SpaceName}}</strong> on {{.SiteName}}.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#fffbeb;border:1px solid #fde68a;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#92400e;font-size:13px;line-height:1.55;">If you believe this happened in error or need clarification, contact support and our team will review the decision.</td>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}The verification badge has been removed from {{.SpaceName}} on {{.SiteName}}.

If you believe this happened in error, contact support: {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'space_verification_revoked'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'af0e1adb93804b95fedd4e68c65d4233';


-- subscription_cancelled: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

If this was unexpected, contact support: {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'subscription_cancelled'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '885629d70a864c3a7b4da336537eab9a';


-- subscription_created: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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
{{if .ActionURL}}Manage subscription: {{.ActionURL}}{{end}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'subscription_created'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '59d17fe600cb86365baaae99ffb0c9e0';


-- subscription_expiring: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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
{{if .ActionURL}}Review subscription: {{.ActionURL}}{{end}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'subscription_expiring'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '4b6763a6f604c2c7819d4159cfa1f344';


-- ticket_confirmation: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email$Ticket #{{.TicketID}} received — {{.Subject}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Ticket #{{.TicketID}} received — {{.Subject}}</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your support ticket is in our queue.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#dbeafe;color:#2563eb;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Support</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">We received your request</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Your support ticket is in our queue. A member of the team will review it and reply as soon as possible.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
{{if .TicketID}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Ticket reference</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.TicketID}}</span>
  </td>
</tr>{{end}}
{{if .Subject}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Subject</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.Subject}}</span>
  </td>
</tr>{{end}}
</table>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#eff6ff;border:1px solid #bfdbfe;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#1e40af;font-size:13px;line-height:1.55;">You can reply directly to this email to add more information to the ticket. Please keep the ticket reference in the subject line.</td>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}We received your support ticket.

Ticket: {{.TicketID}}
Subject: {{.Subject}}

Reply directly to this email to add more information. Need help? {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'ticket_confirmation'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '0894c1e5e45b07186594f22501ae1d96';


-- ticket_response: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email$New response on ticket #{{.TicketID}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>New response on ticket #{{.TicketID}}</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Our team replied to your support ticket.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#dbeafe;color:#2563eb;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Support</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">There is a new response to your ticket</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
{{if .TicketID}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Ticket reference</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.TicketID}}</span>
  </td>
</tr>{{end}}
{{if .Subject}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Subject</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.Subject}}</span>
  </td>
</tr>{{end}}
</table>
<p style="margin:0 0 8px;color:#64748b;font-size:13px;line-height:1.65;">Our team wrote:</p>
{{if .Message}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border-left:4px solid #0f766e;border-radius:10px;">
  <tr>
    <td style="padding:15px 17px;color:#334155;font-size:14px;line-height:1.6;white-space:pre-wrap;">{{.Message}}</td>
  </tr>
</table>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#f0fdfa;border:1px solid #99f6e4;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#115e59;font-size:13px;line-height:1.55;">You can reply directly to this email to continue the conversation.</td>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}There is a new response on your ticket {{.TicketID}} — {{.Subject}}.

{{.Message}}

Reply directly to this email to continue the conversation.
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'ticket_response'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'a5698928a8e935f98d4c1a379caa9e02';


-- ticket_status_update: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email$Ticket #{{.TicketID}} status updated to {{.NewStatus}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Ticket #{{.TicketID}} status updated to {{.NewStatus}}</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your support ticket status was updated.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#dbeafe;color:#2563eb;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Support</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your ticket status changed</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">The status of your support ticket <strong>{{.TicketID}}</strong> was updated.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
{{if .Subject}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Subject</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.Subject}}</span>
  </td>
</tr>{{end}}
{{if .OldStatus}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">Previous status</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.OldStatus}}</span>
  </td>
</tr>{{end}}
{{if .NewStatus}}<tr>
  <td style="padding:12px 16px;border-bottom:1px solid #e2e8f0;">
    <span style="display:inline-block;width:142px;color:#64748b;font-size:12px;font-weight:700;letter-spacing:0.04em;text-transform:uppercase;">New status</span>
    <span style="color:#17263f;font-size:14px;font-weight:650;">{{.NewStatus}}</span>
  </td>
</tr>{{end}}
</table>
{{if .Message}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border-left:4px solid #0f766e;border-radius:10px;">
  <tr>
    <td style="padding:15px 17px;color:#334155;font-size:14px;line-height:1.6;white-space:pre-wrap;">{{.Message}}</td>
  </tr>
</table>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#eff6ff;border:1px solid #bfdbfe;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#1e40af;font-size:13px;line-height:1.55;">Reply to this email if you need to add context or ask a follow-up question.</td>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}Your ticket {{.TicketID}} — {{.Subject}} — changed from {{.OldStatus}} to {{.NewStatus}}.
{{if .Message}}
Note: {{.Message}}
{{end}}
Reply to this email if you need help.
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'ticket_status_update'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '1fe4455d85a1a4fa045a9747acd16096';


-- tip_received: footer gains the guarded postal-address line.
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
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">You received support.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#ede9fe;color:#7c3aed;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Tip</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">You received support</h2>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Someone backed your work with a tip. The details are below — a small moment worth celebrating.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-left:5px solid #7c3aed;border-radius:12px;">
  <tr>
    <td style="padding:17px 18px;">
      {{if .TypeLabel}}<p style="margin:0 0 7px;color:#7c3aed;font-size:11px;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">{{.TypeLabel}}</p>{{end}}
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
          <td style="background-color:#7c3aed;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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

Need help? {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'tip_received'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '7756b231a7eab4d2f0d528e2ff7269c6';


-- verification_granted: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email$Your {{.SiteName}} profile has been verified$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Your {{.SiteName}} profile has been verified</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your verification badge is now live.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#d1fae5;color:#059669;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Verified</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your profile is verified</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 20px;">
  <tr>
    <td align="center" style="padding:16px;border-radius:12px;background-color:#ecfdf5;">
      <span style="display:inline-block;padding:7px 13px;border-radius:999px;background-color:#059669;color:#ffffff;font-size:12px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">Verified profile</span>
    </td>
  </tr>
</table>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Congratulations — your {{.SiteName}} profile has been verified. The verification badge is now shown publicly on your profile.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#f0fdf4;border:1px solid #bbf7d0;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#166534;font-size:13px;line-height:1.55;">Verification helps other members and organizations trust your identity across the community.</td>
  </tr>
</table>
{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#059669;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">View profile</a>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}Your {{.SiteName}} profile has been verified. The badge is now shown publicly.
{{if .ActionURL}}View profile: {{.ActionURL}}{{end}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'verification_granted'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '75280c46d2304d9de5675830262791f2';


-- verification_review: footer gains the guarded postal-address line.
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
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
{{end}}{{if .ActionURL}}View details: {{.ActionURL}}{{end}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'verification_review'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '12e8541eb62b29cd76db7bd2b47a7788';


-- verification_revoked: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email$Your {{.SiteName}} verification was removed$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Your {{.SiteName}} verification was removed</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your verification status changed.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#fef3c7;color:#b45309;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Verification</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your verification status changed</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 20px;">
  <tr>
    <td align="center" style="padding:16px;border-radius:12px;background-color:#fffbeb;">
      <span style="display:inline-block;padding:7px 13px;border-radius:999px;background-color:#d97706;color:#ffffff;font-size:12px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;">Verification removed</span>
    </td>
  </tr>
</table>
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">The verification badge has been removed from your {{.SiteName}} profile.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#fffbeb;border:1px solid #fde68a;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#92400e;font-size:13px;line-height:1.55;">If you believe this happened in error or you need clarification, contact support and our team will review the decision.</td>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}The verification badge has been removed from your {{.SiteName}} profile.

If you believe this happened in error, contact support: {{.SupportURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'verification_revoked'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'a6f4519aa67ef53fad2a061d4be0dd59';


-- weekly_digest: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email$Your weekly {{.SiteName}} digest$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Your weekly {{.SiteName}} digest</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">This week’s community highlights are inside.</div>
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
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Your weekly digest</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">A week can move quickly. Here is a focused roundup of the conversations, guides, and opportunities you may have missed.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:18px 0;background-color:#f8fafc;border:1px solid #e2e8f0;border-radius:12px;">
  <tr><td style="padding:18px;color:#334155;font-size:14px;line-height:1.7;">{{.DigestContent}}</td></tr>
</table>
{{if .SiteURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:8px 0 4px;"><tr><td align="center"><table role="presentation" cellpadding="0" cellspacing="0"><tr><td style="background-color:#0f766e;border-radius:10px;"><a href="{{.SiteURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Catch up on {{.SiteName}}</a></td></tr></table></td></tr></table>{{end}}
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}Here is your weekly {{.SiteName}} digest.

{{if .SiteURL}}Catch up: {{.SiteURL}}{{end}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'weekly_digest'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '8398e0854a323982dc4c491d36ada96a';


-- welcome: footer gains the guarded postal-address line.
UPDATE email_templates
SET subject = $email$Welcome to {{.SiteName}}, {{.UserName}}!$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en" xmlns="http://www.w3.org/1999/xhtml">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="x-apple-disable-message-reformatting">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>Welcome to {{.SiteName}}, {{.UserName}}!</title>
<!--[if mso]>
<style type="text/css">body,table,td,a{font-family:Arial,Helvetica,sans-serif !important;}</style>
<![endif]-->
</head>
<body style="margin:0;padding:0;background-color:#eef4f2;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
<div style="display:none;font-size:1px;line-height:1px;max-height:0;max-width:0;opacity:0;overflow:hidden;mso-hide:all;">Your account is ready — plan, move, and thrive.</div>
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
                <td align="right" valign="middle"><span style="display:inline-block;padding:6px 11px;border-radius:999px;background-color:#dbeafe;color:#1d4ed8;font-size:11px;line-height:1;font-weight:800;letter-spacing:0.08em;text-transform:uppercase;white-space:nowrap;">Welcome</span></td>
              </tr>
            </table>
          </td>
        </tr>
        <tr>
          <td style="background-color:#ffffff;padding:32px;color:#17263f;font-size:15px;line-height:1.65;">
<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Welcome to {{.SiteName}}</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 16px;color:#334155;font-size:15px;line-height:1.65;">Your account is ready. {{.SiteName}} brings the tools, people, and practical guidance for your move into one place — so you can plan with confidence and connect with people who understand the journey.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 22px;border-collapse:separate;border-spacing:0 8px;">
  <tr><td style="padding:13px 15px;background-color:#f0fdfa;border-left:4px solid #0f766e;border-radius:10px;color:#134e4a;font-size:14px;"><strong>Plan</strong> your route with practical checklists and comparison tools.</td></tr>
  <tr><td style="padding:13px 15px;background-color:#f8fafc;border-left:4px solid #2563eb;border-radius:10px;color:#1e3a8a;font-size:14px;"><strong>Move</strong> with destination guides, community knowledge, and expert services.</td></tr>
  <tr><td style="padding:13px 15px;background-color:#f7fee7;border-left:4px solid #65a30d;border-radius:10px;color:#365314;font-size:14px;"><strong>Thrive</strong> with learning, mentorship, opportunities, and diaspora stories.</td></tr>
</table>
{{if .ActionURL}}<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:26px 0;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#0f766e;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.20);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Start exploring</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>{{end}}
<p style="margin:16px 0 0;color:#64748b;font-size:13px;line-height:1.55;">Need a hand getting started? Our support team is always here to help.</p>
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
            You received this email because it relates to your {{.SiteName}} account or subscriptions.{{if .PostalAddress}}<br />{{.PostalAddress}}{{end}}
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{if .UserName}}Hi {{.UserName}},

{{end}}Welcome to {{.SiteName}} — your account is ready.

Plan your route, move with trusted guidance, and thrive with community, learning, mentorship, and opportunities.

Start exploring: {{.ActionURL}}
{{if .PostalAddress}}
{{.PostalAddress}}{{end}}
$email$
WHERE slug = 'welcome'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '434e5f73e38838672818bd295e8046d1';


-- End of migration.
