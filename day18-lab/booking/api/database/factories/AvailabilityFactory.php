<?php

namespace Database\Factories;

use App\Models\User;
use Illuminate\Database\Eloquent\Factories\Factory;

class AvailabilityFactory extends Factory
{
    public function definition(): array
    {
        return [
            'provider_id' => User::factory()->state(['role' => 'provider']),
            'day_of_week' => 1,
            'start_time' => '09:00',
            'end_time' => '12:00',
        ];
    }
}
