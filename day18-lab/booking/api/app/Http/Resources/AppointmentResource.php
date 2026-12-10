<?php

namespace App\Http\Resources;

use Illuminate\Http\Request;
use Illuminate\Http\Resources\Json\JsonResource;

class AppointmentResource extends JsonResource
{
    public function toArray(Request $request): array
    {
        return [
            'id' => $this->id,
            'status' => $this->status,
            'starts_at' => $this->starts_at->format('Y-m-d H:i'),
            'ends_at' => $this->ends_at->format('Y-m-d H:i'),
            'is_upcoming' => $this->status === 'booked' && $this->starts_at->isFuture(),
            'notes' => $this->notes,
            'rating' => $this->rating,
            'review' => $this->review,
            'can_review' => $this->status === 'booked' && $this->ends_at->isPast() && $this->rating === null,
            'service' => new ServiceResource($this->whenLoaded('service')),
            'customer' => $this->whenLoaded('customer', fn () => $this->customer->name),
            'provider' => $this->whenLoaded('provider', fn () => $this->provider->name),
        ];
    }
}
