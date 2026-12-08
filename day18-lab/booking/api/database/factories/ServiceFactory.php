<?php

namespace Database\Factories;

use App\Models\User;
use Illuminate\Database\Eloquent\Factories\Factory;

class ServiceFactory extends Factory
{
    public function definition(): array
    {
        return [
            'provider_id' => User::factory()->state(['role' => 'provider']),
            'name' => fake()->words(2, true),
            'description' => fake()->sentence(),
            'duration_minutes' => 30,
            'price' => 500,
            'active' => true,
        ];
    }
}
