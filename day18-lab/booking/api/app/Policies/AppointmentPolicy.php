<?php

namespace App\Policies;

use App\Models\Appointment;
use App\Models\User;

class AppointmentPolicy
{
    // either side of the appointment may cancel it
    public function cancel(User $user, Appointment $a): bool
    {
        return in_array($user->id, [$a->customer_id, $a->provider_id]);
    }

    // only the customer reschedules
    public function reschedule(User $user, Appointment $a): bool
    {
        return $user->id === $a->customer_id;
    }
}
