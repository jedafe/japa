-- 001352 down — restore stock email template rows and remove
-- notification-specific rows introduced by the up migration.
--
-- Restores only rows whose complete tuple still matches the design installed
-- by the up migration. If an administrator edited a refreshed template after
-- migration, the tuple no longer matches and the custom row is preserved.

-- account_deletion_confirmed: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$account_deletion_confirmed$email$,
    name = $email$Account Deletion Confirmed$email$,
    subject = $email$Your {{.SiteName}} account has been deleted$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Account Deletion Confirmed</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">We're writing to confirm that your {{.SiteName}} account has been permanently deleted.</p>
            <p style="margin: 0 0 16px 0; color: #666666; font-size: 13px;">All of your data, including posts, messages, and preferences, has been removed from our systems in accordance with our privacy policy.</p>
            <p style="margin: 0; color: #666666; font-size: 13px;">If this was a mistake, please contact our support team.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Your {{.SiteName}} account has been permanently deleted. If this was a mistake, please contact support at {{.SupportURL}}.$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": true, "description": "Recipient display name"}, {"name": "SupportURL", "required": true, "description": "Support contact URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'account_deletion_confirmed'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '2ef3cfac135b128d1d25f28b6dc3f171';

-- admin_appeal_submitted: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$admin_appeal_submitted$email$,
    name = $email$Moderation Appeal Submitted$email$,
    subject = $email$[{{.SiteName}}] Moderation appeal from {{.AppellantUsername}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Moderation Appeal Submitted</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            <p style="margin: 0 0 16px 0;">A user has appealed a moderation decision on {{.SiteName}}.</p>
            <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin: 16px 0;">
              <tr>
                <td style="padding: 8px 0; border-bottom: 1px solid #eeeeee;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Appellant:</span>
                  <span style="color: #333333; font-size: 14px;">{{.AppellantUsername}}</span>
                </td>
              </tr>
              <tr>
                <td style="padding: 8px 0; border-bottom: 1px solid #eeeeee;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Action:</span>
                  <span style="color: #333333; font-size: 14px;">{{.ActionType}}</span>
                </td>
              </tr>
              <tr>
                <td style="padding: 8px 0;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Reason:</span>
                  <span style="color: #333333; font-size: 14px;">{{.Reason}}</span>
                </td>
              </tr>
            </table>
            <p style="margin: 0; color: #666666; font-size: 13px;">Please review the appeal in the admin panel.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$A user has appealed a moderation decision:\n\nUser: {{.AppellantUsername}}\nAction appealed: {{.ActionType}}\nReason: {{.Reason}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "AppellantUsername", "required": true, "description": "Appellant username"}, {"name": "ActionType", "required": true, "description": "Moderation action appealed"}, {"name": "Reason", "required": true, "description": "Appeal reason"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'admin_appeal_submitted'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'f787f81860a26078c343aaee4c18d9c1';

-- admin_content_reported: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$admin_content_reported$email$,
    name = $email$Content Reported$email$,
    subject = $email$[{{.SiteName}}] Content reported by {{.ReporterUsername}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Content Reported on {{.SiteName}}</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            <p style="margin: 0 0 16px 0;">Content has been reported on {{.SiteName}}.</p>
            <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin: 16px 0;">
              <tr>
                <td style="padding: 8px 0; border-bottom: 1px solid #eeeeee;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Reported by:</span>
                  <span style="color: #333333; font-size: 14px;">{{.ReporterUsername}}</span>
                </td>
              </tr>
              <tr>
                <td style="padding: 8px 0;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Reason:</span>
                  <span style="color: #333333; font-size: 14px;">{{.Reason}}</span>
                </td>
              </tr>
            </table>
            <table role="presentation" cellpadding="0" cellspacing="0" style="margin: 24px 0;">
              <tr>
                <td style="background-color: #0f766e; border-radius: 6px;">
                  <a href="{{.ContentURL}}" target="_blank" style="display: inline-block; padding: 12px 24px; color: #ffffff; font-size: 15px; font-weight: 600; text-decoration: none; border-radius: 6px;">View Reported Content</a>
                </td>
              </tr>
            </table>
            <p style="margin: 0; color: #666666; font-size: 13px;">Please review the reported content and take appropriate action.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Content has been reported on {{.SiteName}}:\n\nReported by: {{.ReporterUsername}}\nReason: {{.Reason}}\nContent URL: {{.ContentURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "ReporterUsername", "required": true, "description": "User who reported"}, {"name": "Reason", "required": true, "description": "Report reason"}, {"name": "ContentURL", "required": true, "description": "Reported content URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'admin_content_reported'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '6a94696d96717219e9c04ca165457218';

-- admin_new_user: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$admin_new_user$email$,
    name = $email$New User Registration$email$,
    subject = $email$[{{.SiteName}}] New user registered: {{.NewUsername}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>New User Registered on {{.SiteName}}</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            <p style="margin: 0 0 16px 0;">A new user has registered on {{.SiteName}}.</p>
            <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin: 16px 0;">
              <tr>
                <td style="padding: 8px 0; border-bottom: 1px solid #eeeeee;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Username:</span>
                  <span style="color: #333333; font-size: 14px;">{{.NewUsername}}</span>
                </td>
              </tr>
              <tr>
                <td style="padding: 8px 0; border-bottom: 1px solid #eeeeee;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Email:</span>
                  <span style="color: #333333; font-size: 14px;">{{.NewEmail}}</span>
                </td>
              </tr>
              <tr>
                <td style="padding: 8px 0;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Registered:</span>
                  <span style="color: #333333; font-size: 14px;">{{.Timestamp}}</span>
                </td>
              </tr>
            </table>
            <p style="margin: 0; color: #666666; font-size: 13px;">Review the new registration in the admin panel.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$A new user has registered on {{.SiteName}}:\n\nUsername: {{.NewUsername}}\nEmail: {{.NewEmail}}\nRegistered at: {{.Timestamp}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "NewUsername", "required": true, "description": "New user username"}, {"name": "NewEmail", "required": true, "description": "New user email"}, {"name": "Timestamp", "required": true, "description": "Registration time"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'admin_new_user'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '3541775d1eccd6d16295b315cc4f2aeb';

-- appeal_resolved: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$appeal_resolved$email$,
    name = $email$Appeal Resolved$email$,
    subject = $email$[{{.SiteName}}] Your appeal has been reviewed$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Appeal Reviewed</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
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
</html>$email$,
    plain_text_body = $email$Your appeal{{if .SubjectLabel}} regarding {{.SubjectLabel}}{{end}} has been reviewed.\n\n{{if eq .Outcome "overturn"}}Outcome: appeal granted — the decision has been reversed.{{else if eq .Outcome "upheld"}}Outcome: appeal denied — the original decision stands.{{else}}Outcome: dismissed.{{end}}{{if .ResolutionNote}}\n\nNote from the reviewer:\n{{.ResolutionNote}}{{end}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Appellant username"}, {"name": "SubjectLabel", "required": false, "description": "Human label of the appealed decision"}, {"name": "Outcome", "required": true, "description": "upheld | overturn | dismissed"}, {"name": "ResolutionNote", "required": false, "description": "Reviewer note"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'appeal_resolved'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '3c2326913acfce0f3b9a7316f48839b8';

-- certificate_issued: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$certificate_issued$email$,
    name = $email$Certificate Issued$email$,
    subject = $email$Your certificate for {{.CourseName}} is ready!$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Certificate Issued</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Congratulations! Your certificate for <strong>{{.CourseName}}</strong> is ready.</p>
            <table role="presentation" cellpadding="0" cellspacing="0" style="margin: 24px 0;">
              <tr>
                <td style="background-color: #0f766e; border-radius: 6px;">
                  <a href="{{.CertificateURL}}" target="_blank" style="display: inline-block; padding: 12px 24px; color: #ffffff; font-size: 15px; font-weight: 600; text-decoration: none; border-radius: 6px;">View Certificate</a>
                </td>
              </tr>
            </table>
            <p style="margin: 0; color: #666666; font-size: 13px;">You can also download your certificate at any time from your learning dashboard.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Congratulations, {{.UserName}}! Your certificate for {{.CourseName}} is ready.\n\nView it here: {{.CertificateURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": true, "description": "Recipient display name"}, {"name": "CourseName", "required": true, "description": "Course or track name"}, {"name": "CertificateURL", "required": true, "description": "Certificate download URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'certificate_issued'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '44449654915c1345879713079b31d8b1';

-- community_digest: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$community_digest$email$,
    name = $email$Community Digest$email$,
    subject = $email$Weekly Community Digest — {{.SiteName}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Weekly Community Digest from {{.SiteName}}</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            <h2 style="margin: 0 0 16px 0; font-size: 18px;">Weekly Community Digest</h2>
            {{.DigestContent}}
          </td>
        </tr>
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Weekly Community Digest — {{.SiteName}}\n\nView online: {{.SiteURL}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "DigestContent", "required": true, "description": "Rendered digest sections"}, {"name": "SiteURL", "required": false, "description": "Site home URL"}, {"name": "LogoURL", "required": false, "description": "Brand logo URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'community_digest'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'aa8ad9038b4a27637714d7f78b5de536';

-- course_completed: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$course_completed$email$,
    name = $email$Course Completed$email$,
    subject = $email$You completed {{.CourseName}}!$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Course Completed</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Congratulations! You have completed <strong>{{.CourseName}}</strong>.</p>
            <p style="margin: 0 0 16px 0; color: #666666; font-size: 13px;">Your dedication and effort have paid off. You can now view your certificate and share your achievement with others.</p>
            <table role="presentation" cellpadding="0" cellspacing="0" style="margin: 24px 0;">
              <tr>
                <td style="background-color: #0f766e; border-radius: 6px;">
                  <a href="{{.SiteURL}}" target="_blank" style="display: inline-block; padding: 12px 24px; color: #ffffff; font-size: 15px; font-weight: 600; text-decoration: none; border-radius: 6px;">View Certificate</a>
                </td>
              </tr>
            </table>
            <p style="margin: 0; color: #666666; font-size: 13px;">Keep learning and exploring new opportunities.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Congratulations, {{.UserName}}! You have completed {{.CourseName}}.$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": true, "description": "Recipient display name"}, {"name": "CourseName", "required": true, "description": "Course or track name"}, {"name": "SiteURL", "required": true, "description": "Site URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'course_completed'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '62d32383103a9772a134d786fff3f12d';

-- daily_digest: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$daily_digest$email$,
    name = $email$Daily Digest$email$,
    subject = $email$Your daily {{.SiteName}} digest$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Your Daily Digest from {{.SiteName}}</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Here's your daily digest from {{.SiteName}}.</p>
            {{.DigestContent}}
            <table role="presentation" cellpadding="0" cellspacing="0" style="margin: 24px 0;">
              <tr>
                <td style="background-color: #0f766e; border-radius: 6px;">
                  <a href="{{.SiteURL}}" target="_blank" style="display: inline-block; padding: 12px 24px; color: #ffffff; font-size: 15px; font-weight: 600; text-decoration: none; border-radius: 6px;">View All</a>
                </td>
              </tr>
            </table>
            <p style="margin: 0; color: #666666; font-size: 13px;">You can manage your notification preferences in your account settings.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Your daily {{.SiteName}} digest\n\n{{.DigestContent}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": true, "description": "Recipient display name"}, {"name": "DigestContent", "required": true, "description": "Rendered digest items"}, {"name": "SiteURL", "required": true, "description": "Site URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'daily_digest'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '23f59fc3f448332f1885284e21d7c284';

-- email_changed: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$email_changed$email$,
    name = $email$Email Address Changed$email$,
    subject = $email$Your {{.SiteName}} email address has been updated$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Email Address Changed</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">The email address on your {{.SiteName}} account has been changed.</p>
            <p style="margin: 0 0 16px 0; color: #666666; font-size: 13px;">If you made this change, no further action is needed. If you didn't make this change, please contact our support team immediately.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Your {{.SiteName}} account email has been changed. If you did not make this change, please contact support immediately at {{.SupportURL}}.$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": true, "description": "Recipient display name"}, {"name": "SupportURL", "required": true, "description": "Support contact URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'email_changed'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'b6b4f1f662ab3485bb76672505bd764c';

-- email_verification: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$email_verification$email$,
    name = $email$Email Verification$email$,
    subject = $email$Verify your email for {{.SiteName}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Verify Your Email</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Welcome to {{.SiteName}}! To complete your registration and unlock every feature, please verify your email address by clicking the button below. The link is valid for <strong>{{.Expiry}}</strong>.</p>
            <table role="presentation" cellpadding="0" cellspacing="0" style="margin: 24px 0;">
              <tr>
                <td style="background-color: #0f766e; border-radius: 6px;">
                  <a href="{{.ActionURL}}" target="_blank" style="display: inline-block; padding: 12px 24px; color: #ffffff; font-size: 15px; font-weight: 600; text-decoration: none; border-radius: 6px;">Verify Email Address</a>
                </td>
              </tr>
            </table>
            <p style="margin: 0 0 8px 0; color: #666666; font-size: 13px;">If the button doesn't work, copy and paste this link into your browser:</p>
            <p style="margin: 0 0 16px 0; word-break: break-all;">
              <a href="{{.ActionURL}}" style="color: #0f766e; font-size: 13px; text-decoration: underline;">{{.ActionURL}}</a>
            </p>
            <p style="margin: 0; color: #666666; font-size: 13px;">If you didn't create an account with us, you can safely ignore this email.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Verify your email: {{.ActionURL}} (expires in {{.Expiry}})$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name"}, {"name": "ActionURL", "required": true, "description": "Verification link"}, {"name": "Expiry", "required": true, "description": "Link expiry duration"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'email_verification'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '194536e6d515e5ea2de0d8709229db8d';

-- login_alert: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$login_alert$email$,
    name = $email$New Login Alert$email$,
    subject = $email$New sign-in to your {{.SiteName}} account$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>New Sign-In to Your {{.SiteName}} Account</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">A new sign-in to your {{.SiteName}} account was detected. Here are the details:</p>
            <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin: 16px 0;">
              <tr>
                <td style="padding: 8px 0; border-bottom: 1px solid #eeeeee;">
                  <span style="display: inline-block; width: 120px; color: #666666; font-size: 13px;">Device:</span>
                  <span style="color: #333333; font-size: 14px;">{{.DeviceInfo}}</span>
                </td>
              </tr>
              <tr>
                <td style="padding: 8px 0; border-bottom: 1px solid #eeeeee;">
                  <span style="display: inline-block; width: 120px; color: #666666; font-size: 13px;">Location:</span>
                  <span style="color: #333333; font-size: 14px;">{{.Location}}</span>
                </td>
              </tr>
              <tr>
                <td style="padding: 8px 0;">
                  <span style="display: inline-block; width: 120px; color: #666666; font-size: 13px;">Time:</span>
                  <span style="color: #333333; font-size: 14px;">{{.Timestamp}}</span>
                </td>
              </tr>
            </table>
            <p style="margin: 0; color: #666666; font-size: 13px;">If this wasn't you, please reset your password immediately.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$A new sign-in to your {{.SiteName}} account was detected.\nDevice: {{.DeviceInfo}}\nLocation: {{.Location}}\nTime: {{.Timestamp}}\n\nIf this was not you, please reset your password immediately.$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": true, "description": "Recipient display name"}, {"name": "DeviceInfo", "required": true, "description": "Browser/device info"}, {"name": "Location", "required": true, "description": "Geographic location"}, {"name": "Timestamp", "required": true, "description": "Login timestamp"}, {"name": "SupportURL", "required": true, "description": "Support contact URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'login_alert'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '372b8ebf0f2b5a28070b1eaa05ecdb15';

-- newsletter: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$newsletter$email$,
    name = $email$Newsletter$email$,
    subject = $email${{.Subject}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>{{.Subject}}</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{.Content}}
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{.Subject}}

You are receiving this campaign from {{.SiteName}}.

Read it online: {{.SiteURL}}
Manage your subscription: {{.SiteURL}}/unsubscribe$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "Subject", "required": true, "description": "Campaign subject"}, {"name": "Content", "required": true, "description": "Campaign HTML content"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'newsletter'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '2d48db9433ad557cd701a5916ef8cf4a';

-- newsletter_confirm: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$newsletter_confirm$email$,
    name = $email$Newsletter Subscription Confirmation$email$,
    subject = $email$Confirm your {{.SiteName}} newsletter subscription$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Confirm your subscription</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            <p style="margin: 0 0 16px 0;">Please confirm your newsletter subscription by clicking the button below.</p>
            {{if .ActionURL}}<p style="margin: 0 0 24px 0; text-align: center;"><a href="{{.ActionURL}}" style="display: inline-block; background-color: #0f766e; color: #ffffff; padding: 12px 28px; border-radius: 6px; text-decoration: none; font-weight: 600;">Confirm subscription</a></p>{{end}}
            {{if .Expiry}}<p style="margin: 0 0 16px 0; color: #666666; font-size: 13px;">This link expires in {{.Expiry}}.</p>{{end}}
            <p style="margin: 0 0 16px 0; color: #666666; font-size: 13px;">If you did not sign up, you can safely ignore this email — you will not receive any further messages.</p>
          </td>
        </tr>
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Please confirm your {{.SiteName}} newsletter subscription: {{.ActionURL}} — this link expires in {{.Expiry}}. If you did not sign up, ignore this email.$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "ActionURL", "required": true, "description": "Subscription confirmation link"}, {"name": "SiteURL", "required": false, "description": "Site home URL"}, {"name": "Expiry", "required": false, "description": "Confirmation link expiry"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'newsletter_confirm'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'd01b8f5314026250f109d8beed98bbdf';

-- notification: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$notification$email$,
    name = $email$Notification$email$,
    subject = $email${{.Title}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>{{.Title}}</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .Title}}<h2 style="margin: 0 0 16px 0; font-size: 18px; color: #111111;">{{.Title}}</h2>{{end}}
            {{if .Body}}<p style="margin: 0 0 16px 0; white-space: pre-wrap;">{{.Body}}</p>{{end}}
            {{if .ActionURL}}<table role="presentation" cellpadding="0" cellspacing="0" style="margin: 24px 0;">
              <tr>
                <td style="background-color: #0f766e; border-radius: 6px;">
                  <a href="{{.ActionURL}}" target="_blank" style="display: inline-block; padding: 12px 24px; color: #ffffff; font-size: 15px; font-weight: 600; text-decoration: none; border-radius: 6px;">View</a>
                </td>
              </tr>
            </table>{{end}}
          </td>
        </tr>
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email${{.Title}}\n\n{{.Body}}{{if .ActionURL}}\n\nView: {{.ActionURL}}{{end}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "Title", "required": true, "description": "Notification title/subject"}, {"name": "Body", "required": true, "description": "Notification body text"}, {"name": "ActionURL", "required": false, "description": "Deep link for the CTA button"}, {"name": "LogoURL", "required": false, "description": "Brand logo URL"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'notification'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '3344d2216bfed86117b2e3f257e5c98d';

-- org_verification_granted: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$org_verification_granted$email$,
    name = $email$Organization Verification Granted$email$,
    subject = $email${{.OrgName}} has been verified on {{.SiteName}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Organization Verified</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Your organization <strong>{{.OrgName}}</strong> has been verified — the badge is now shown publicly on its profile.</p>
            {{if .ActionURL}}<p style="margin: 0 0 24px 0; text-align: center;"><a href="{{.ActionURL}}" style="display: inline-block; background-color: #0f766e; color: #ffffff; padding: 12px 28px; border-radius: 6px; text-decoration: none; font-weight: 600;">View Organization</a></p>{{end}}
          </td>
        </tr>
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Your organization {{.OrgName}} has been verified on {{.SiteName}} — the badge is now shown publicly.{{if .ActionURL}} View it: {{.ActionURL}}{{end}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name"}, {"name": "OrgName", "required": true, "description": "Organization name"}, {"name": "ActionURL", "required": false, "description": "Organization profile link"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'org_verification_granted'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '0663123123d5ea1b3308840468a246dd';

-- organization_invitation: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$organization_invitation$email$,
    name = $email$Organization Invitation$email$,
    subject = $email$You have been invited to join {{.OrgName}} on {{.SiteName}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Organization Invitation</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">You have been invited to join <strong>{{.OrgName}}</strong>{{if .Role}} as a <strong>{{.Role}}</strong>{{end}} on {{.SiteName}}.</p>
            {{if .ActionURL}}<p style="margin: 0 0 24px 0; text-align: center;"><a href="{{.ActionURL}}" style="display: inline-block; background-color: #0f766e; color: #ffffff; padding: 12px 28px; border-radius: 6px; text-decoration: none; font-weight: 600;">Accept Invitation</a></p>{{end}}
            <p style="margin: 0 0 16px 0; color: #666666; font-size: 13px;">If you did not expect this invitation, you can safely ignore this email.</p>
          </td>
        </tr>
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$You have been invited to join {{.OrgName}}{{if .Role}} as a {{.Role}}{{end}} on {{.SiteName}}. Accept: {{.ActionURL}} — if you did not expect this, ignore this email.$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name"}, {"name": "OrgName", "required": true, "description": "Organization name"}, {"name": "Role", "required": false, "description": "Invited role"}, {"name": "ActionURL", "required": true, "description": "Invitation accept link"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'organization_invitation'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'c7a45d1f45e2a48308c6cf5354dcb154';

-- password_reset: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$password_reset$email$,
    name = $email$Password Reset$email$,
    subject = $email$Reset your {{.SiteName}} password$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Reset Your Password</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">We received a request to reset the password for your account. Click the button below to choose a new password. The link is valid for <strong>{{.Expiry}}</strong>.</p>
            <table role="presentation" cellpadding="0" cellspacing="0" style="margin: 24px 0;">
              <tr>
                <td style="background-color: #0f766e; border-radius: 6px;">
                  <a href="{{.ActionURL}}" target="_blank" style="display: inline-block; padding: 12px 24px; color: #ffffff; font-size: 15px; font-weight: 600; text-decoration: none; border-radius: 6px;">Reset Password</a>
                </td>
              </tr>
            </table>
            <p style="margin: 0 0 8px 0; color: #666666; font-size: 13px;">If the button doesn't work, copy and paste this link into your browser:</p>
            <p style="margin: 0 0 16px 0; word-break: break-all;">
              <a href="{{.ActionURL}}" style="color: #0f766e; font-size: 13px; text-decoration: underline;">{{.ActionURL}}</a>
            </p>
            <p style="margin: 0; color: #666666; font-size: 13px;">If you didn't request a password reset, you can safely ignore this email. Your password will remain unchanged.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Click here to reset your password: {{.ActionURL}} (expires in {{.Expiry}})$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name"}, {"name": "ActionURL", "required": true, "description": "Password reset link"}, {"name": "Expiry", "required": true, "description": "Link expiry duration"}, {"name": "SupportURL", "required": true, "description": "Support contact URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'password_reset'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '3e04a5e18fccee1eaf388caa6782839a';

-- payment_failed: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$payment_failed$email$,
    name = $email$Payment Failed$email$,
    subject = $email$Payment to {{.SiteName}} was unsuccessful$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Payment Failed</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Your payment of <strong>{{.Amount}} {{.Currency}}</strong> was unsuccessful.</p>
            <p style="margin: 0 0 16px 0; color: #666666; font-size: 13px;">Reason: {{.FailureReason}}</p>
            <p style="margin: 0; color: #666666; font-size: 13px;">Please update your payment method or try again.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Your payment of {{.Amount}} {{.Currency}} to {{.SiteName}} was unsuccessful.\nReason: {{.FailureReason}}\n\nPlease update your payment method or try again.$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": true, "description": "Recipient display name"}, {"name": "Amount", "required": true, "description": "Payment amount"}, {"name": "Currency", "required": true, "description": "Currency code"}, {"name": "FailureReason", "required": true, "description": "Reason for failure"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'payment_failed'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'ba3d2390ddf33d1d9f7df3ce71720289';

-- payment_receipt: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$payment_receipt$email$,
    name = $email$Payment Receipt$email$,
    subject = $email$Receipt from {{.SiteName}} — {{.Amount}} {{.Currency}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Payment Receipt from {{.SiteName}}</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Thank you for your payment. Here are the details:</p>
            <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin: 16px 0;">
              <tr>
                <td style="padding: 8px 0; border-bottom: 1px solid #eeeeee;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Amount:</span>
                  <span style="color: #333333; font-size: 14px;">{{.Amount}} {{.Currency}}</span>
                </td>
              </tr>
              <tr>
                <td style="padding: 8px 0; border-bottom: 1px solid #eeeeee;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Description:</span>
                  <span style="color: #333333; font-size: 14px;">{{.Description}}</span>
                </td>
              </tr>
              <tr>
                <td style="padding: 8px 0; border-bottom: 1px solid #eeeeee;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Transaction ID:</span>
                  <span style="color: #333333; font-size: 14px;">{{.TransactionID}}</span>
                </td>
              </tr>
              <tr>
                <td style="padding: 8px 0;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Payment method:</span>
                  <span style="color: #333333; font-size: 14px;">{{.PaymentMethod}}</span>
                </td>
              </tr>
            </table>
            <p style="margin: 0; color: #666666; font-size: 13px;">A receipt has been sent to your email address.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Payment receipt from {{.SiteName}}\n\nAmount: {{.Amount}} {{.Currency}}\nDescription: {{.Description}}\nTransaction ID: {{.TransactionID}}\nPayment method: {{.PaymentMethod}}\n\nThank you!$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": true, "description": "Recipient display name"}, {"name": "Amount", "required": true, "description": "Payment amount"}, {"name": "Currency", "required": true, "description": "Currency code"}, {"name": "Description", "required": true, "description": "Payment description"}, {"name": "TransactionID", "required": true, "description": "Transaction reference"}, {"name": "PaymentMethod", "required": true, "description": "Payment method used"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'payment_receipt'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'aa3978476d2a104af2302b59100360b7';

-- space_verification_granted: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$space_verification_granted$email$,
    name = $email$Space Verification Granted$email$,
    subject = $email${{.SpaceName}} has been verified on {{.SiteName}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Space Verified</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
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
            <p style="margin: 0 0 16px 0;">Your space <strong>{{.SpaceName}}</strong> has been verified — the badge is now shown publicly on the space.</p>
            {{if .ActionURL}}<p style="margin: 0 0 24px 0; text-align: center;"><a href="{{.ActionURL}}" style="display: inline-block; background-color: #0f766e; color: #ffffff; padding: 12px 28px; border-radius: 6px; text-decoration: none; font-weight: 600;">View Space</a></p>{{end}}
          </td>
        </tr>
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Your space {{.SpaceName}} has been verified on {{.SiteName}} — the badge is now shown publicly.{{if .ActionURL}} View it: {{.ActionURL}}{{end}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name"}, {"name": "SpaceName", "required": true, "description": "Space name"}, {"name": "ActionURL", "required": false, "description": "Space page link"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'space_verification_granted'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '8691f78b1a9a2cb13db1ac0b830c853a';

-- space_verification_revoked: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$space_verification_revoked$email$,
    name = $email$Space Verification Revoked$email$,
    subject = $email$Verification removed from {{.SpaceName}} on {{.SiteName}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Space Verification Revoked</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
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
            <p style="margin: 0 0 16px 0;">The verification badge on your space <strong>{{.SpaceName}}</strong> has been removed by our review team.</p>
            <p style="margin: 0 0 16px 0; color: #666666; font-size: 13px;">If you believe this was done in error, please contact our support team.</p>
          </td>
        </tr>
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$The verification badge on your space {{.SpaceName}} has been removed. If you believe this was done in error, contact support{{if .SupportURL}}: {{.SupportURL}}{{end}}.$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name"}, {"name": "SpaceName", "required": true, "description": "Space name"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'space_verification_revoked'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'af0e1adb93804b95fedd4e68c65d4233';

-- subscription_cancelled: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$subscription_cancelled$email$,
    name = $email$Subscription Cancelled$email$,
    subject = $email$Your {{.SiteName}} subscription has been cancelled$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Subscription Cancelled</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Your <strong>{{.PlanName}}</strong> subscription has been cancelled.</p>
            <p style="margin: 0 0 16px 0; color: #666666; font-size: 13px;">You will have access to premium features until <strong>{{.AccessUntil}}</strong>.</p>
            <table role="presentation" cellpadding="0" cellspacing="0" style="margin: 24px 0;">
              <tr>
                <td style="background-color: #0f766e; border-radius: 6px;">
                  <a href="{{.SiteURL}}" target="_blank" style="display: inline-block; padding: 12px 24px; color: #ffffff; font-size: 15px; font-weight: 600; text-decoration: none; border-radius: 6px;">Go to Dashboard</a>
                </td>
              </tr>
            </table>
            <p style="margin: 0; color: #666666; font-size: 13px;">We hope to see you again soon.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Your {{.SiteName}} {{.PlanName}} subscription has been cancelled. You will have access until {{.AccessUntil}}.$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": true, "description": "Recipient display name"}, {"name": "PlanName", "required": true, "description": "Subscription plan name"}, {"name": "AccessUntil", "required": true, "description": "Access end date"}, {"name": "SiteURL", "required": true, "description": "Site URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'subscription_cancelled'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'c585a97b4691470183af7a77c0910701';

-- subscription_created: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$subscription_created$email$,
    name = $email$Subscription Started$email$,
    subject = $email$Your {{.SiteName}} subscription is active$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Subscription Started</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Your <strong>{{.PlanName}}</strong> subscription is now active. Thank you for subscribing!</p>
            <table role="presentation" cellpadding="0" cellspacing="0" style="margin: 24px 0;">
              <tr>
                <td style="background-color: #0f766e; border-radius: 6px;">
                  <a href="{{.SiteURL}}" target="_blank" style="display: inline-block; padding: 12px 24px; color: #ffffff; font-size: 15px; font-weight: 600; text-decoration: none; border-radius: 6px;">Go to Dashboard</a>
                </td>
              </tr>
            </table>
            <p style="margin: 0; color: #666666; font-size: 13px;">Next billing date: {{.NextBillingDate}}</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Your {{.PlanName}} subscription is now active. Thank you for subscribing!\n\nNext billing date: {{.NextBillingDate}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": true, "description": "Recipient display name"}, {"name": "PlanName", "required": true, "description": "Subscription plan name"}, {"name": "NextBillingDate", "required": true, "description": "Next billing date"}, {"name": "SiteURL", "required": true, "description": "Site URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'subscription_created'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'f55b3a79ddaeb9d6a7df988472a9e510';

-- subscription_expiring: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$subscription_expiring$email$,
    name = $email$Subscription Expiring Soon$email$,
    subject = $email$Your {{.SiteName}} subscription expires soon$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Subscription Expiring Soon</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Your <strong>{{.PlanName}}</strong> subscription will expire on <strong>{{.ExpiryDate}}</strong>.</p>
            <p style="margin: 0 0 16px 0; color: #666666; font-size: 13px;">Renew now to maintain uninterrupted access to all features.</p>
            <table role="presentation" cellpadding="0" cellspacing="0" style="margin: 24px 0;">
              <tr>
                <td style="background-color: #0f766e; border-radius: 6px;">
                  <a href="{{.SiteURL}}" target="_blank" style="display: inline-block; padding: 12px 24px; color: #ffffff; font-size: 15px; font-weight: 600; text-decoration: none; border-radius: 6px;">Renew Now</a>
                </td>
              </tr>
            </table>
            <p style="margin: 0; color: #666666; font-size: 13px;">Questions? Contact our support team.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Your {{.SiteName}} {{.PlanName}} subscription will expire on {{.ExpiryDate}}. Renew to maintain access.$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": true, "description": "Recipient display name"}, {"name": "PlanName", "required": true, "description": "Subscription plan name"}, {"name": "ExpiryDate", "required": true, "description": "Expiry date"}, {"name": "SiteURL", "required": true, "description": "Renewal URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'subscription_expiring'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '01ac99b352c465466230be2a0a7afdea';

-- ticket_confirmation: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$ticket_confirmation$email$,
    name = $email$Support Ticket Confirmation$email$,
    subject = $email$Ticket #{{.TicketID}} received — {{.Subject}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Ticket #{{.TicketID}} Received</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Your support ticket has been received.</p>
            <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin: 16px 0;">
              <tr>
                <td style="padding: 8px 0; border-bottom: 1px solid #eeeeee;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Ticket ID:</span>
                  <span style="color: #333333; font-size: 14px;">{{.TicketID}}</span>
                </td>
              </tr>
              <tr>
                <td style="padding: 8px 0;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Subject:</span>
                  <span style="color: #333333; font-size: 14px;">{{.Subject}}</span>
                </td>
              </tr>
            </table>
            <p style="margin: 0; color: #666666; font-size: 13px;">We will respond to your ticket as soon as possible.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Your support ticket has been received.\n\nTicket ID: {{.TicketID}}\nSubject: {{.Subject}}\n\nWe will respond shortly.$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": true, "description": "Recipient display name"}, {"name": "TicketID", "required": true, "description": "Ticket identifier"}, {"name": "Subject", "required": true, "description": "Ticket subject"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'ticket_confirmation'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '0894c1e5e45b07186594f22501ae1d96';

-- ticket_response: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$ticket_response$email$,
    name = $email$New Response to Your Ticket$email$,
    subject = $email$New response on ticket #{{.TicketID}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>New Response to Your Ticket #{{.TicketID}}</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">A staff member has responded to your ticket <strong>#{{.TicketID}}</strong>.</p>
            <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin: 16px 0;">
              <tr>
                <td style="padding: 8px 0; border-bottom: 1px solid #eeeeee;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Subject:</span>
                  <span style="color: #333333; font-size: 14px;">{{.Subject}}</span>
                </td>
              </tr>
            </table>
            <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin: 16px 0; background-color: #f8fafc; border-radius: 6px;">
              <tr>
                <td style="padding: 16px; color: #333333; font-size: 14px; line-height: 1.6;">
                  {{.Message}}
                </td>
              </tr>
            </table>
            <p style="margin: 0; color: #666666; font-size: 13px;">You can reply to this email to continue the conversation.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$A staff member has responded to your ticket #{{.TicketID}}.\n\n{{.Message}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": true, "description": "Recipient display name"}, {"name": "TicketID", "required": true, "description": "Ticket identifier"}, {"name": "Subject", "required": true, "description": "Ticket subject"}, {"name": "Message", "required": true, "description": "Response content"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'ticket_response'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'a5698928a8e935f98d4c1a379caa9e02';

-- ticket_status_update: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$ticket_status_update$email$,
    name = $email$Ticket Status Updated$email$,
    subject = $email$Ticket #{{.TicketID}} status updated to {{.NewStatus}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Ticket #{{.TicketID}} Updated</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Your ticket <strong>#{{.TicketID}}</strong> has been updated.</p>
            <table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin: 16px 0;">
              <tr>
                <td style="padding: 8px 0; border-bottom: 1px solid #eeeeee;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Subject:</span>
                  <span style="color: #333333; font-size: 14px;">{{.Subject}}</span>
                </td>
              </tr>
              <tr>
                <td style="padding: 8px 0; border-bottom: 1px solid #eeeeee;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Status:</span>
                  <span style="color: #333333; font-size: 14px;">{{.OldStatus}} → {{.NewStatus}}</span>
                </td>
              </tr>
              {{if .Message}}
              <tr>
                <td style="padding: 8px 0;">
                  <span style="display: inline-block; width: 140px; color: #666666; font-size: 13px;">Message:</span>
                  <span style="color: #333333; font-size: 14px;">{{.Message}}</span>
                </td>
              </tr>
              {{end}}
            </table>
            <p style="margin: 0; color: #666666; font-size: 13px;">You can reply to this email to add more information to your ticket.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Your ticket #{{.TicketID}} has been updated:\n\nSubject: {{.Subject}}\nStatus: {{.OldStatus}} → {{.NewStatus}}\n\n{{.Message}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": true, "description": "Recipient display name"}, {"name": "TicketID", "required": true, "description": "Ticket identifier"}, {"name": "Subject", "required": true, "description": "Ticket subject"}, {"name": "OldStatus", "required": true, "description": "Previous status"}, {"name": "NewStatus", "required": true, "description": "New status"}, {"name": "Message", "required": false, "description": "Status change message"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'ticket_status_update'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '1fe4455d85a1a4fa045a9747acd16096';

-- verification_granted: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$verification_granted$email$,
    name = $email$Verification Granted$email$,
    subject = $email$Your {{.SiteName}} profile has been verified$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Verification Granted</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Your {{.SiteName}} profile has been verified — the badge is now shown publicly on your profile.</p>
            {{if .ActionURL}}<p style="margin: 0 0 24px 0; text-align: center;"><a href="{{.ActionURL}}" style="display: inline-block; background-color: #0f766e; color: #ffffff; padding: 12px 28px; border-radius: 6px; text-decoration: none; font-weight: 600;">View Profile</a></p>{{end}}
          </td>
        </tr>
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Your {{.SiteName}} profile has been verified — the badge is now shown publicly on your profile.{{if .ActionURL}} View it: {{.ActionURL}}{{end}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name"}, {"name": "ActionURL", "required": false, "description": "Profile link"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'verification_granted'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '75280c46d2304d9de5675830262791f2';

-- verification_review: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$verification_review$email$,
    name = $email$Verification Request Reviewed$email$,
    subject = $email$Your {{.SiteName}} verification request was {{.Status}}$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Verification Request Reviewed</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Your verification request has been <strong>{{.Status}}</strong> by our review team.</p>
            {{if .Note}}<p style="margin: 0 0 16px 0; padding: 12px 16px; background-color: #f4f4f7; border-left: 3px solid #0f766e; color: #555555;">Note from the reviewer: {{.Note}}</p>{{end}}
            {{if .ActionURL}}<p style="margin: 0 0 24px 0; text-align: center;"><a href="{{.ActionURL}}" style="display: inline-block; background-color: #0f766e; color: #ffffff; padding: 12px 28px; border-radius: 6px; text-decoration: none; font-weight: 600;">Track Request</a></p>{{end}}
          </td>
        </tr>
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Your verification request has been {{.Status}} by our review team.{{if .Note}} Note from the reviewer: {{.Note}}{{end}}{{if .ActionURL}} Track it: {{.ActionURL}}{{end}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name"}, {"name": "Status", "required": true, "description": "Review outcome (approved/rejected)"}, {"name": "Note", "required": false, "description": "Reviewer note"}, {"name": "ActionURL", "required": false, "description": "Request tracking link"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'verification_review'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'f4ce09b1aa863d60d93e66419ba1f3b9';

-- verification_revoked: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$verification_revoked$email$,
    name = $email$Verification Revoked$email$,
    subject = $email$Your {{.SiteName}} verification was removed$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Verification Revoked</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Your {{.SiteName}} profile verification badge has been removed.</p>
            <p style="margin: 0 0 16px 0; color: #666666; font-size: 13px;">If you believe this was done in error, please contact our support team.</p>
          </td>
        </tr>
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Your {{.SiteName}} profile verification badge has been removed. If you believe this was done in error, contact support{{if .SupportURL}}: {{.SupportURL}}{{end}}.$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": false, "description": "Recipient display name"}, {"name": "SupportURL", "required": false, "description": "Support contact URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'verification_revoked'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = 'a6f4519aa67ef53fad2a061d4be0dd59';

-- weekly_digest: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$weekly_digest$email$,
    name = $email$Weekly Digest$email$,
    subject = $email$Your weekly {{.SiteName}} digest$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Your Weekly Digest from {{.SiteName}}</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">{{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Here's your weekly digest from {{.SiteName}}.</p>
            {{.DigestContent}}
            <table role="presentation" cellpadding="0" cellspacing="0" style="margin: 24px 0;">
              <tr>
                <td style="background-color: #0f766e; border-radius: 6px;">
                  <a href="{{.SiteURL}}" target="_blank" style="display: inline-block; padding: 12px 24px; color: #ffffff; font-size: 15px; font-weight: 600; text-decoration: none; border-radius: 6px;">View All</a>
                </td>
              </tr>
            </table>
            <p style="margin: 0; color: #666666; font-size: 13px;">You can manage your notification preferences in your account settings.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Your weekly {{.SiteName}} digest\n\n{{.DigestContent}}$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": true, "description": "Recipient display name"}, {"name": "DigestContent", "required": true, "description": "Rendered digest items"}, {"name": "SiteURL", "required": true, "description": "Site URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'weekly_digest'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '8398e0854a323982dc4c491d36ada96a';

-- welcome: restore the pre-migration stock tuple only when the refreshed
-- tuple is still exactly what this migration installed.
UPDATE email_templates
SET type = $email$welcome$email$,
    name = $email$Welcome Email$email$,
    subject = $email$Welcome to {{.SiteName}}, {{.UserName}}!$email$,
    html_body = $email$<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<meta name="color-scheme" content="light">
<title>Welcome to {{.SiteName}}</title>
</head>
<body style="margin: 0; padding: 0; background-color: #f4f4f7; font-family: -apple-system, BlinkMacSystemFont, 'Segoe UI', Roboto, Helvetica, Arial, sans-serif; -webkit-font-smoothing: antialiased;">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="background-color: #f4f4f7; padding: 32px 0;">
  <tr>
    <td align="center">
      <table role="presentation" width="600" cellpadding="0" cellspacing="0" style="max-width: 600px; width: 100%; background-color: #ffffff; border-radius: 8px; overflow: hidden; box-shadow: 0 2px 8px rgba(0,0,0,0.06);">
        <!-- Header -->
        <tr>
          <td style="background-color: #0f766e; padding: 24px 32px; text-align: center;">
            {{if .LogoURL}}<img src="{{.LogoURL}}" alt="{{.SiteName}}" height="44" style="display: inline-block; max-height: 44px; margin: 0 auto; border: 0; outline: none; text-decoration: none;" />{{else}}<h1 style="margin: 0; color: #ffffff; font-size: 22px; font-weight: 600; letter-spacing: -0.02em;">Welcome to {{.SiteName}}</h1>{{end}}
          </td>
        </tr>
        <!-- Body -->
        <tr>
          <td style="padding: 32px; color: #333333; font-size: 15px; line-height: 1.6;">
            {{if .UserName}}<p style="margin: 0 0 16px 0;">Hi {{.UserName}},</p>{{end}}
            <p style="margin: 0 0 16px 0;">Your account is ready. {{.SiteName}} is your home for connecting with the Nigerian diaspora, discovering opportunities abroad, and sharing your journey with a community that understands.</p>
            <table role="presentation" cellpadding="0" cellspacing="0" style="margin: 24px 0;">
              <tr>
                <td style="background-color: #0f766e; border-radius: 6px;">
                  <a href="{{.ActionURL}}" target="_blank" style="display: inline-block; padding: 12px 24px; color: #ffffff; font-size: 15px; font-weight: 600; text-decoration: none; border-radius: 6px;">Go to Dashboard</a>
                </td>
              </tr>
            </table>
            <p style="margin: 0; color: #666666; font-size: 13px;">If you have any questions, our support team is always here to help.</p>
          </td>
        </tr>
        <!-- Footer -->
        <tr>
          <td style="padding: 24px 32px; text-align: center; font-size: 12px; color: #999999; border-top: 1px solid #eeeeee; background-color: #fafafa;">
            <p style="margin: 0 0 8px 0;">&copy; {{.SiteName}} &mdash; Your journey, connected.</p>
            <p style="margin: 0;">Need help? <a href="{{.SupportURL}}" style="color: #0f766e; text-decoration: none;">Contact support</a></p>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>$email$,
    plain_text_body = $email$Welcome to {{.SiteName}}, {{.UserName}}! Visit us at {{.SiteURL}}.$email$,
    variables = $email$[{"name": "SiteName", "required": true, "description": "Brand name"}, {"name": "UserName", "required": true, "description": "Recipient display name"}, {"name": "SiteURL", "required": true, "description": "Site home URL"}]$email$::jsonb,
    updated_at = now()
WHERE slug = 'welcome'
  AND md5(concat_ws(chr(31), type, name, subject, html_body, plain_text_body, variables::text, is_active::text)) = '434e5f73e38838672818bd295e8046d1';

-- Remove rows introduced by this migration.
DELETE FROM email_templates WHERE slug = 'academy_course_approved';
DELETE FROM email_templates WHERE slug = 'academy_instructor_approved';
DELETE FROM email_templates WHERE slug = 'broadcast';
DELETE FROM email_templates WHERE slug = 'calendar_reminder';
DELETE FROM email_templates WHERE slug = 'service_booking_cancelled';
DELETE FROM email_templates WHERE slug = 'service_booking_confirmed';
DELETE FROM email_templates WHERE slug = 'service_booking_declined';
DELETE FROM email_templates WHERE slug = 'service_booking_disputed';
DELETE FROM email_templates WHERE slug = 'service_booking_fulfilled';
DELETE FROM email_templates WHERE slug = 'service_booking_new';
DELETE FROM email_templates WHERE slug = 'service_booking_reminder';
DELETE FROM email_templates WHERE slug = 'tip_received';


-- Remove the dedicated email-logo settings seeded above. Runtime resolution
-- then falls back to the site logo settings or bundled assets.
DELETE FROM system_settings WHERE key IN (
    'appearance.email_logo_url',
    'appearance.email_logo_url_dark'
);

-- End of down migration.
