package email

// HTML content fragments for JapaConnect transactional emails. The fragments
// are rendered first with html/template (so user values are escaped), then
// wrapped in the shared branded shell in shell.go. This keeps the layout in
// one place while preserving the compiled-template fallback required by
// ADR-055.
//
// Template variables:
//   - {{.SiteName}}    — configured site name
//   - {{.SiteURL}}     — base URL of the site
//   - {{.UserName}}    — display name of the recipient (optional)
//   - {{.ActionURL}}   — primary action link
//   - {{.Expiry}}      — human-readable expiry string
//   - {{.SupportURL}}  — support/help page
//   - {{.LogoURL}}     — dark-on-light horizontal wordmark URL
//   - {{.LogoDarkURL}} — white horizontal wordmark URL

// passwordResetHTML is the content fragment for the password reset email.
//
// #nosec G101 // not a real credential
const passwordResetHTML = `<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Reset your password</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 16px;color:#334155;">We received a request to reset the password for your {{.SiteName}} account. Choose a new password using the secure button below. The link is valid for <strong>{{.Expiry}}</strong>.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:26px 0;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#0f766e;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.22);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Reset password</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#fff7ed;border:1px solid #fed7aa;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#9a3412;font-size:13px;line-height:1.55;">
      <strong>Security check:</strong> if you did not request this reset, ignore this email. Your password will remain unchanged.
    </td>
  </tr>
</table>
<p style="margin:0 0 7px;color:#64748b;font-size:13px;">If the button does not work, copy and paste this link into your browser:</p>
<p style="margin:0;word-break:break-all;"><a href="{{.ActionURL}}" style="color:#0f766e;font-size:13px;text-decoration:underline;">{{.ActionURL}}</a></p>`

// emailVerifyHTML is the content fragment for the email verification email.
const emailVerifyHTML = `<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Verify your email address</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 16px;color:#334155;">Welcome to {{.SiteName}}. Confirming your email secures your account and unlocks the community, learning, planning, and marketplace features available to you.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:26px 0;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#0f766e;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.22);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Verify email address</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 18px;background-color:#f0fdfa;border:1px solid #99f6e4;border-radius:12px;">
  <tr>
    <td style="padding:14px 16px;color:#115e59;font-size:13px;line-height:1.55;">
      This verification link is valid for <strong>{{.Expiry}}</strong>. If you did not create an account, you can safely ignore this email.
    </td>
  </tr>
</table>
<p style="margin:0 0 7px;color:#64748b;font-size:13px;">If the button does not work, copy and paste this link into your browser:</p>
<p style="margin:0;word-break:break-all;"><a href="{{.ActionURL}}" style="color:#0f766e;font-size:13px;text-decoration:underline;">{{.ActionURL}}</a></p>`

// welcomeHTML is the content fragment for the welcome email sent after
// registration or first successful login.
const welcomeHTML = `<h2 style="margin:0 0 14px;color:#071a35;font-size:25px;line-height:1.25;font-weight:800;letter-spacing:-0.025em;">Welcome to {{.SiteName}}</h2>
{{if .UserName}}<p style="margin:0 0 14px;color:#334155;">Hi {{.UserName}},</p>{{end}}
<p style="margin:0 0 18px;color:#334155;">Your account is ready. {{.SiteName}} brings the tools, people, and practical guidance for your move into one place — so you can plan with confidence and connect with people who understand the journey.</p>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:0 0 22px;border-collapse:separate;border-spacing:0 8px;">
  <tr>
    <td style="padding:13px 15px;background-color:#f0fdfa;border-left:4px solid #0f766e;border-radius:10px;color:#134e4a;font-size:14px;"><strong>Plan</strong> your route with practical checklists and comparison tools.</td>
  </tr>
  <tr>
    <td style="padding:13px 15px;background-color:#f8fafc;border-left:4px solid #2563eb;border-radius:10px;color:#1e3a8a;font-size:14px;"><strong>Move</strong> with destination guides, community knowledge, and expert services.</td>
  </tr>
  <tr>
    <td style="padding:13px 15px;background-color:#f7fee7;border-left:4px solid #65a30d;border-radius:10px;color:#365314;font-size:14px;"><strong>Thrive</strong> with learning, mentorship, opportunities, and diaspora stories.</td>
  </tr>
</table>
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="margin:24px 0 8px;">
  <tr>
    <td align="center">
      <table role="presentation" cellpadding="0" cellspacing="0">
        <tr>
          <td style="background-color:#0f766e;border-radius:10px;box-shadow:0 6px 16px rgba(15,118,110,0.22);">
            <a href="{{.ActionURL}}" target="_blank" style="display:inline-block;padding:13px 28px;color:#ffffff;font-size:15px;line-height:1;font-weight:800;text-decoration:none;border-radius:10px;">Start exploring</a>
          </td>
        </tr>
      </table>
    </td>
  </tr>
</table>
<p style="margin:16px 0 0;color:#64748b;font-size:13px;">Need a hand getting started? Our support team is always here to help.</p>`
