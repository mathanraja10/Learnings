<?php

namespace App\Events;

use Illuminate\Broadcasting\Channel;
use Illuminate\Broadcasting\InteractsWithSockets;
use Illuminate\Contracts\Broadcasting\ShouldBroadcastNow;
use Illuminate\Foundation\Events\Dispatchable;

// Public: anyone looking at this service's times refetches them. Carries no personal data.
class SlotsChanged implements ShouldBroadcastNow
{
    use Dispatchable, InteractsWithSockets;

    /** @param string[] $dates Y-m-d dates whose open times changed */
    public function __construct(public int $serviceId, public array $dates) {}

    public function broadcastOn(): array { return [new Channel('service.'.$this->serviceId)]; }

    public function broadcastAs(): string { return 'slots.changed'; }

    public function broadcastWith(): array { return ['service_id' => $this->serviceId, 'dates' => array_values(array_unique($this->dates))]; }
}
