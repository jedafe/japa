-- 001263 — seed the appeal_resolved email_templates slug so the §22
-- appellant-facing resolution notification routes through the ADR-055
-- DB-template chain (admin-editable via Control → Email Templates) instead
-- of relying solely on the generic ticket status-update copy. Idempotent
-- on slug.

INSERT INTO email_templates (type, name, slug, subject, html_body, plain_text_body, variables, is_active)
SELECT 'appeal_resolved', 'Appeal Resolved', 'appeal_resolved',
 '[{{.SiteName}}] Your appeal has been reviewed',
 '<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Appeal Reviewed</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, ''Segoe UI'', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            <h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>
          </td>
        </tr>
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Your appeal{{if .SubjectLabel}} regarding <strong>{{.SubjectLabel}}</strong>{{end}} has been reviewed by our moderation team.</p>
            <p style="margin: 0 0 16px 0;">{{if eq .Outcome "overturn"}}<strong>Outcome: appeal granted.</strong> The decision has been reversed.{{else if eq .Outcome "upheld"}}<strong>Outcome: appeal denied.</strong> The original decision stands.{{else}}<strong>Outcome: dismissed.</strong>{{end}}</p>
            {{if .ResolutionNote}}<p style="margin: 0 0 16px 0; padding: 12px 16px; background-color: #f4f4f7; border-radius: 6px;"><strong>Note from the reviewer:</strong><br>{{.ResolutionNote}}</p>{{end}}
            <p style="margin: 0; color: #6b7280; font-size: 13px;">You can view the full conversation on your support thread in Messages → Support → Appeals.</p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>',
 'Your appeal{{if .SubjectLabel}} regarding {{.SubjectLabel}}{{end}} has been reviewed.\n\n{{if eq .Outcome "overturn"}}Outcome: appeal granted — the decision has been reversed.{{else if eq .Outcome "upheld"}}Outcome: appeal denied — the original decision stands.{{else}}Outcome: dismissed.{{end}}{{if .ResolutionNote}}\n\nNote from the reviewer:\n{{.ResolutionNote}}{{end}}',
 '[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Appellant username"}, {"name": "SubjectLabel", "required": false, "description": "Human label of the appealed decision"}, {"name": "Outcome", "required": true, "description": "upheld | overturn | dismissed"}, {"name": "ResolutionNote", "required": false, "description": "Reviewer note"}]'::jsonb,
 true
WHERE NOT EXISTS (SELECT 1 FROM email_templates WHERE slug = 'appeal_resolved');
