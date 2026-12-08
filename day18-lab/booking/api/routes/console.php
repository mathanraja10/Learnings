<?php

use Illuminate\Foundation\Inspiring;
use Illuminate\Support\Facades\Artisan;

Artisan::command('inspire', function () {
    $this->comment(Inspiring::quote());
})->purpose('Display an inspiring quote');

// Needs `php artisan schedule:work` (dev) or a cron entry running `schedule:run` every minute (prod).
\Illuminate\Support\Facades\Schedule::command('appointments:send-reminders')->everyThirtyMinutes();
