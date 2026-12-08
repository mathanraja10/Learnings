<?php

namespace App\Services;

use App\Models\Appointment;
use App\Models\Availability;
use App\Models\Service;
use Carbon\Carbon;
use Carbon\CarbonInterface;

// Works out which time slots are free for a service on a given date.
class SlotService
{
    /** @return array<int, array{starts_at: string, ends_at: string, available: bool}> */
    public function forDate(Service $service, CarbonInterface $date, ?int $ignoreAppointmentId = null): array
    {
        $windows = Availability::where('provider_id', $service->provider_id)
            ->where('day_of_week', $date->dayOfWeek)
            ->orderBy('start_time')->get();

        // load the day's booked appointments once (not one query per slot)
        $booked = Appointment::active()
            ->where('provider_id', $service->provider_id)
            ->whereBetween('starts_at', [$date->copy()->startOfDay(), $date->copy()->endOfDay()])
            ->when($ignoreAppointmentId, fn ($q) => $q->where('id', '!=', $ignoreAppointmentId))
            ->get(['starts_at', 'ends_at']);

        $slots = [];
        foreach ($windows as $w) {
            $cursor = Carbon::parse($date->toDateString().' '.$w->start_time);
            $end = Carbon::parse($date->toDateString().' '.$w->end_time);

            while ($cursor->copy()->addMinutes($service->duration_minutes)->lte($end)) {
                $slotEnd = $cursor->copy()->addMinutes($service->duration_minutes);
                $taken = $booked->contains(fn ($a) => $a->starts_at < $slotEnd && $a->ends_at > $cursor);

                $slots[] = [
                    'starts_at' => $cursor->format('Y-m-d H:i'),
                    'ends_at' => $slotEnd->format('Y-m-d H:i'),
                    'available' => ! $taken && $cursor->gt(now()),
                ];
                $cursor = $slotEnd;
            }
        }

        return $slots;
    }

    public function isAvailable(Service $service, CarbonInterface $start, ?int $ignoreAppointmentId = null): bool
    {
        $wanted = $start->format('Y-m-d H:i');

        return collect($this->forDate($service, $start, $ignoreAppointmentId))
            ->contains(fn ($s) => $s['starts_at'] === $wanted && $s['available']);
    }
}
