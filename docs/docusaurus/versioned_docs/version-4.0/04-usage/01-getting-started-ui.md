---
sidebar_position: 1
title: Web Interface & Login
---

# Web Interface & Login

MediaHub embeds its Angular single-page Web UI directly into the Go server binary.

---

## 🌐 Accessing the UI

1. Start your MediaHub server (e.g. `./mediahub serve`).
2. Open your web browser and navigate to `http://localhost:8080` (or your configured port/domain).
3. You will be greeted by the MediaHub login screen.

---

## 🔑 Login & First-Run Admin Setup

### 1. Default Admin Credentials
When MediaHub starts up for the first time without an existing database:
* If `--password` or `MEDIAHUB_PASSWORD` was provided, the default `admin` account is created with that password.
* If no password was provided, MediaHub automatically generates a **random 10-character password** and prints it to the console output:
  ```text
  [INFO] Initialized admin user. Password: aB3xK9pL2q
  ```

### 2. Logging In
Enter `admin` as the username along with your admin password on the login screen.

### 3. Resetting the Admin Password
If you forget the admin password, reset it using the `--reset_pw` CLI flag:

```bash
./mediahub serve --reset_pw=true --password "NewSecurePassword123"
```
On startup, MediaHub updates the existing `admin` user's password to `NewSecurePassword123`.

### 4. Single Sign-On (OIDC / SSO) *(New in v3.2)*
When OIDC integration is enabled (`auth.oidc.enabled = true`), the login page presents a **Login via Single Sign-On** button alongside the standard username/password form. 

Clicking this button redirects users to your enterprise Identity Provider (e.g., Keycloak, Authentik, Okta) to complete authentication. Upon first successful login, MediaHub automatically provisions an SSO account (account type `oidc`) matched to the external OIDC subject, seeded with the permissions of the template user configured in `auth.oidc.default_user_rights` (if such a user exists).

### 5. Enforced SSO & Administrator Break-Glass (`/login?local=1`)
In enterprise environments, administrators can disable local login forms to enforce SSO-only access across the organization by configuring:

```toml
[auth.oidc]
enabled = true
disable_login_page = true
```

* **Standard User Behavior**: Unauthenticated visits to the application automatically direct users to authenticate via the external Identity Provider. Direct visits to `/login` display the SSO login button with local login forms hidden.
* **Administrator Break-Glass Bypass**: If your Identity Provider is down, misconfigured, or unreachable, administrators can bypass the OIDC enforcement by directly navigating to:

  ```
  http://<mediahub-host>:<port>/login?local=1
  ```

  Visiting `/login?local=1` instructs the login page to bypass the disabled state and display the username and password form. Administrators can then sign in with their local administrative credentials (such as the primary `admin` account) to perform emergency maintenance and restore system settings.

---

## 🧭 Navigating the Dashboard

Once logged in, the top navigation header provides access to:
* **Databases**: View all media databases you have permissions to access, view stats (file count, total storage footprint), and open database viewers.
* **User Management** *(Admin only)*: Manage global users, grant database-level permissions, and manage Service Accounts & API keys.
* **Audit Logs** *(Admin only)*: View detailed access logs (if audit logging is enabled).
* **Settings & Logout**: Manage individual profile settings or end your session.

---

## 📥 Viewing & Downloading Entries

* Entries can be displayed as a **grid** or **list**:
  * **Grid View overlays**: Images display their preview directly. Videos show a play icon followed by the duration truncated to whole seconds (`M:SS`, or `H:MM:SS` for videos of 60 minutes or longer). Audio entries show a waveform icon with the duration. Generic files (*Other files*) show a file icon with the uppercase file type badge (e.g., `ZIP`, `PDF`).
  * **List View**: Displays dynamic media columns alongside a column per custom field, showing `COORDINATE` values as `📍 lat, lng` with a link to OpenStreetMap.
  * **Filtering**: Use the quick **Media Type** filter (`Images`, `Audio`, `Video`, `Other files`) or add custom/media/standard filter conditions in the filter panel.
* Opening an entry shows its preview/player, **Media Type**, populated media properties, and all custom metadata fields. Unset/null media properties (such as duration for images) are hidden automatically to keep the modal uncluttered, while custom metadata fields remain visible even when null.
* Clicking **Download** always retrieves the file **exactly as stored** (original format and resolution). Custom WebP previews can also be uploaded, replaced, or deleted via the [`/entry/{id}/preview`](../05-api-reference/08-entry-management.md) API endpoints.
* To retrieve a file as a **different format or resolution** (e.g. `?format=webp&width=1024&fit=cut`), use the [`GET /api/database/{id}/entry/{id}/file`](../05-api-reference/08-entry-management.md) endpoint — on-the-fly transformations are an API capability and do not modify the stored original.
