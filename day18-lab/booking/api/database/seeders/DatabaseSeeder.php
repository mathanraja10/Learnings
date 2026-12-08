<?php

namespace Database\Seeders;

use App\Models\Availability;
use App\Models\Service;
use App\Models\User;
use Illuminate\Database\Seeder;

class DatabaseSeeder extends Seeder
{
    // Demo accounts (password: "password"): provider@example.com, customer@example.com
    public function run(): void
    {
        $provider = User::create(['name' => 'Dr. Priya', 'email' => 'provider@example.com', 'password' => 'password', 'role' => 'provider']);
        User::create(['name' => 'Arun Customer', 'email' => 'customer@example.com', 'password' => 'password', 'role' => 'customer']);

        foreach ([['General Checkup', 30, 500], ['Dental Cleaning', 45, 800], ['Consultation', 15, 300]] as [$name, $mins, $price]) {
            $provider->services()->create(['name' => $name, 'description' => "$name with Dr. Priya", 'duration_minutes' => $mins, 'price' => $price]);
        }

        // Monday-Friday: 09:00-13:00 and 14:00-17:00
        foreach (range(1, 5) as $day) {
            Availability::create(['provider_id' => $provider->id, 'day_of_week' => $day, 'start_time' => '09:00', 'end_time' => '13:00']);
            Availability::create(['provider_id' => $provider->id, 'day_of_week' => $day, 'start_time' => '14:00', 'end_time' => '17:00']);
        }
    }
}
