<?php

namespace App\Events;

use App\Http\Resources\AppointmentResource;
use App\Models\Appointment;
use Illuminate\Broadcasting\Channel;
use Illuminate\Broadcasting\InteractsWithSockets;
use Illuminate\Broadcasting\PrivateChannel;
use Illuminate\Contracts\Broadcasting\ShouldBroadcastNow;
use Illuminate\Foundation\Events\Dispatchable;

// Pushed to the two people on an appointment (private channels) the moment it changes.
class AppointmentChanged implements ShouldBroadcastNow
{
    use Dispatchable, InteractsWithSockets;

    public function __construct(public Appointment $appointment, public string $action, public string $by) {}

    public function broadcastOn(): array
    {
        return [
            new PrivateChannel('App.Models.User.'.$this->appointment->customer_id),
            new PrivateChannel('App.Models.User.'.$this->appointment->provider_id),
        ];
    }

    public function broadcastAs(): string { return 'appointment.changed'; }

    public function broadcastWith(): array
    {
        $this->appointment->loadMissing(['service', 'customer', 'provider']);

        return [
            'action' => $this->action,          // booked | rescheduled | cancelled | reviewed
            'by' => $this->by,
            'appointment' => (new AppointmentResource($this->appointment))->resolve(),
        ];
    }
}
