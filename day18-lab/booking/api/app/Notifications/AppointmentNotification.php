<?php

namespace App\Notifications;

use App\Models\Appointment;
use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Notifications\Messages\MailMessage;
use Illuminate\Notifications\Notification;

// Queued: stored in the notifications table (shown in the app) + sent by email.
class AppointmentNotification extends Notification implements ShouldQueue
{
    use Queueable;

    public function __construct(public Appointment $appointment, public string $kind) {}

    public function via(object $notifiable): array
    {
        return ['database', 'mail'];
    }

    private function message(): string
    {
        $a = $this->appointment->loadMissing('service');
        $when = $a->starts_at->format('D, d M Y \a\t h:i A');

        return match ($this->kind) {
            'booked'      => "Booked: {$a->service->name} on {$when}",
            'rescheduled' => "Rescheduled: {$a->service->name} is now {$when}",
            'cancelled'   => "Cancelled: {$a->service->name} on {$when}",
            'reminder'    => "Reminder: {$a->service->name} is coming up on {$when}",
        };
    }

    public function toMail(object $notifiable): MailMessage
    {
        return (new MailMessage)->subject('Appointment '.$this->kind)->line($this->message());
    }

    public function toArray(object $notifiable): array
    {
        return ['kind' => $this->kind, 'appointment_id' => $this->appointment->id, 'message' => $this->message()];
    }
}
