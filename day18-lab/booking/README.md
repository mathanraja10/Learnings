# BookEasy – Online Appointment Booking (Laravel API + React)

Customers book appointments with service providers.

| Feature | Where |
|---|---|
| Customer + provider login/register (Sanctum tokens, roles) | `api/app/Http/Controllers/AuthController.php`, `web/src/AuthContext.jsx`, `AuthPage.jsx` |
| Services management (provider CRUD, pause/activate) | `ServiceController`, `ServicePolicy`, `web/src/ServicesManager.jsx` |
| Weekly availability → available time slots | `AvailabilityController`, `app/Services/SlotService.php`, `AvailabilityEditor.jsx`, `SlotPicker.jsx` |
| Booking (double-booking safe) | `AppointmentController@store` (transaction + row lock) |
| Reschedule & cancel | `AppointmentController@update / cancel`, `AppointmentPolicy` |
| Booking history (upcoming / past) | `GET /api/appointments?when=upcoming|past`, `AppointmentList.jsx` |
| Reminder notifications | `appointments:send-reminders` command (scheduled) → `SendAppointmentReminder` job → `AppointmentNotification` (database + mail) → bell in the UI |

## Run
```bash
cd api
# set DB_PASSWORD in .env, create the database:
php -r '$p=new PDO("mysql:host=127.0.0.1","root","PASSWORD");$p->exec("create database if not exists booking_lab");'
php artisan migrate --seed
php artisan serve                 # API :8000
php artisan queue:work            # background jobs (notifications, reminders)
php artisan schedule:work         # runs appointments:send-reminders every 30 min

cd ../web && npm install && npm run dev   # UI :5173 (Vite proxies /api -> :8000)
```
Demo logins (password `password`): `customer@example.com`, `provider@example.com`.
Mail uses the `log` mailer by default, so emails land in `api/storage/logs/laravel.log`.
Try the reminder by hand: `php artisan appointments:send-reminders --hours=48`.

Tests: `cd api && php artisan test` (13 feature tests).

## API
| Method | Path | Auth |
|---|---|---|
| POST | /api/register, /api/login | – |
| GET | /api/services, /api/services/{id}, /api/services/{id}/slots?date=YYYY-MM-DD | – |
| POST/PUT/DELETE | /api/services[/{id}] | provider (own) |
| GET/PUT | /api/availability | provider |
| GET | /api/appointments?when=upcoming\|past | any |
| POST | /api/appointments `{service_id, starts_at}` | customer |
| PATCH | /api/appointments/{id} `{starts_at}` (reschedule) | customer (own) |
| POST | /api/appointments/{id}/cancel | customer or provider of it |
| GET / POST | /api/notifications, /api/notifications/read | any |

## How the three skills show up
- **Laravel CRUD + Eloquent + Resources + jobs**: User hasMany services/availabilities/appointments; Appointment belongsTo customer/provider/service; API Resources shape the JSON; queued notifications and the reminder job run in the background.
- **React forms**: `useForm` (client-side validation, touched fields, Laravel 422 errors mapped onto fields) used by login/register, service form and the availability editor.
- **Optimistic UI**: booking, reschedule, cancel (`useAppointments`) and service create/delete/pause (`ServicesManager`) update the screen first and roll back if the API refuses.
- **Global auth context**: `AuthProvider` / `useAuth()`; role decides whether the customer or provider screens render.
- **Composition**: `Card`, `DataList` (render prop), compound `Tabs` (shared state via context), `Shell` layout.

## Testing and deployment (Day 22)

**Playwright E2E** (`e2e/`): 17 tests drive the real React UI against the real Laravel API.
`cd e2e && npm install && npx playwright install chromium && npm test`
Playwright boots Laravel on a throwaway SQLite DB (port 8100) and Vite (port 5199), so every call is cross-origin and CORS is exercised. Covers auth and validation, search → book → reschedule → cancel → history, double-booking protection, provider notifications, service create with photo upload (multipart), pause/delete, pagination meta, and CORS headers.
Tests create their own users and services, so they also run against any deployed stack: `BASE_URL=https://staging.example.com npx playwright test --grep @smoke`.

**Containers**: `api/Dockerfile` (PHP 8.3 + Apache), `web/Dockerfile` (Vite build served by nginx, which proxies `/api` and `/storage` to Laravel, so staging is same-origin). `docker-compose.staging.yml` runs MySQL, API, queue worker, scheduler and web:
`cp .env.staging.example .env.staging` (set APP_KEY and DB_PASSWORD), then `docker compose -f docker-compose.staging.yml --env-file .env.staging up -d --build` and open http://localhost:8080.

**CI/CD** (`.github/workflows/booking.yml`): PHPUnit → Playwright → container smoke test (builds the images, starts the whole stack, runs `@smoke`) → push images to GHCR → deploy to staging over SSH → run `@smoke` against the staging URL. The deploy job is skipped with a notice until you set secret `STAGING_SSH_KEY` and variables `STAGING_URL`, `STAGING_HOST`, `STAGING_USER` (and `.env.staging` on the server).

## Realtime (Day 23)

Bookings, moves, cancellations, reviews and open time slots now update on every open screen without a refresh. Laravel broadcasts through **Reverb** (WebSockets); React listens with **Laravel Echo**.

- `AppointmentChanged` goes to the two people on the appointment over **private** channels (`App.Models.User.{id}`, authorised at `POST /api/broadcasting/auth` with the same bearer token). `SlotsChanged` goes to a **public** `service.{id}` channel and carries only the dates that changed, no personal data.
- A broken socket server never breaks a booking: the broadcast is wrapped and reported, the HTTP request still succeeds (tested).
- UI: a Live / Connecting / Offline pill, toasts for changes made by the other person, a provider dashboard that updates by itself, and a slot picker that refetches when someone else takes a time.
- New features: booking notes, ratings and reviews (service rating chips), add-to-calendar (.ics), dark mode.

Run locally (four terminals): `php artisan serve`, `php artisan reverb:start --port=8081`, `php artisan queue:work`, `npm run dev` (web). `api/.env` needs the `REVERB_*` lines from `.env.example`; `web/.env.development` already has the matching `VITE_REVERB_*`.
Tests: `php artisan test` (27) and `cd e2e && npm test` (19, including two-browser realtime tests; Playwright starts Reverb itself).

## Deploying to the LAN server (shared MySQL + GHCR)

1. **Shared MySQL, once per server:** copy `deploy/shared-mysql/` to `/opt/apps/mysql`, `docker network create mysql-db`, `cp .env.example .env`, set the root password, `docker compose up -d`.
2. **This project's database:** `./create-database.sh booking booking '<password>'` (own database + own user).
3. **App folder:** `/opt/apps/booking/.env.server` from `.env.server.example`.
4. **Shared nginx:** `deploy/booking.conf` → `/opt/apps/nginx/conf.d/`, then `docker exec nginx nginx -t && docker exec nginx nginx -s reload`.
5. **Deploys:** every push to `main` builds the images, pushes them to GHCR and the self-hosted runner on the server runs `docker-compose.server.yml`, then the `@smoke` tests against `STAGING_URL`.
