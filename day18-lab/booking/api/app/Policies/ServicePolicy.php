<?php

namespace App\Policies;

use App\Models\Service;
use App\Models\User;

class ServicePolicy
{
    public function create(User $user): bool
    {
        return $user->isProvider();
    }

    // provider can only touch their own services
    public function update(User $user, Service $service): bool
    {
        return $user->isProvider() && $service->provider_id === $user->id;
    }

    public function delete(User $user, Service $service): bool
    {
        return $this->update($user, $service);
    }
}
