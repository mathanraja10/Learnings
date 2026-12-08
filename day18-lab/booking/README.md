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
