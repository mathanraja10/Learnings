<?php

namespace Database\Factories;

use App\Models\Service;
use App\Models\User;
use Illuminate\Database\Eloquent\Factories\Factory;

class AppointmentFactory extends Factory
{
    public function definition(): array
    {
        $service = Service::factory()->create();
        $start = now()->addDays(2)->setTime(10, 0);

        return [
            'customer_id' => User::factory(),
            'provider_id' => $service->provider_id,
            'service_id' => $service->id,
            'starts_at' => $start,
            'ends_at' => $start->copy()->addMinutes(30),
            'status' => 'booked',
        ];
    }
}
