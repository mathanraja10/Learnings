<?php

namespace App\Jobs;

use App\Models\Appointment;
use App\Notifications\AppointmentNotification;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Queue\Queueable;

// Background job: remind the customer, then mark so we never remind twice.
class SendAppointmentReminder implements ShouldQueue
{
    use Queueable;

    public int $tries = 3;

    public function __construct(public Appointment $appointment) {}

    public function handle(): void
    {
        $a = $this->appointment->fresh();
        if (! $a || $a->status !== 'booked' || $a->reminder_sent_at) {
            return; // cancelled or already reminded in the meantime
        }

        $a->customer->notify(new AppointmentNotification($a, 'reminder'));
        $a->update(['reminder_sent_at' => now()]);
    }
}
