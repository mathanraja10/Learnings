<?php

namespace App\Console\Commands;

use App\Jobs\SendAppointmentReminder;
use App\Models\Appointment;
use Illuminate\Console\Command;

class SendReminders extends Command
{
    protected $signature = 'appointments:send-reminders {--hours=24 : Remind this many hours ahead}';
    protected $description = 'Queue reminders for appointments starting soon';

    public function handle(): int
    {
        $count = 0;

        Appointment::active()
            ->whereNull('reminder_sent_at')
            ->whereBetween('starts_at', [now(), now()->addHours((int) $this->option('hours'))])
            ->each(function (Appointment $a) use (&$count) {
                SendAppointmentReminder::dispatch($a);
                $count++;
            });

        $this->info("Queued {$count} reminder(s).");

        return self::SUCCESS;
    }
}
