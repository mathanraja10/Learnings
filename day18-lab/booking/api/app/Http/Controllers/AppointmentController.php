<?php

namespace App\Http\Controllers;

use App\Http\Requests\BookAppointmentRequest;
use App\Http\Resources\AppointmentResource;
use App\Models\Appointment;
use App\Models\Service;
use App\Models\User;
use App\Notifications\AppointmentNotification;
use App\Services\SlotService;
use Carbon\Carbon;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Gate;
use Illuminate\Validation\ValidationException;

class AppointmentController extends Controller
{
    public function __construct(private SlotService $slots) {}

    // Booking history. Customer sees their bookings, provider sees bookings for them.
    // ?when=upcoming | past
    public function index(Request $request)
    {
        $user = $request->user();
        $relation = $user->isProvider() ? $user->providerAppointments() : $user->appointments();

        $appointments = $relation
            ->with(['service', 'customer', 'provider'])
            ->when($request->query('when') === 'upcoming', fn ($q) => $q->active()->upcoming()->orderBy('starts_at'))
            ->when($request->query('when') === 'past', fn ($q) => $q->where(fn ($w) => $w->where('starts_at', '<', now())->orWhere('status', 'cancelled'))->orderByDesc('starts_at'))
            ->when(! $request->query('when'), fn ($q) => $q->orderByDesc('starts_at'));

        // ?per_page=10&page=2 returns a page plus meta; without it the full list (the UI filters client-side)
        return AppointmentResource::collection(
            $request->filled('per_page') ? $appointments->paginate(min($request->integer('per_page'), 50))->withQueryString() : $appointments->get()
        );
    }

    public function store(BookAppointmentRequest $request)
    {
        abort_if($request->user()->isProvider(), 403, 'Only customers can book.');

        $service = Service::where('active', true)->findOrFail($request->integer('service_id'));
        $start = Carbon::createFromFormat('Y-m-d H:i', $request->input('starts_at'));

        $appointment = $this->bookSafely($service, $start, function () use ($request, $service, $start) {
            return Appointment::create([
                'customer_id' => $request->user()->id,
                'provider_id' => $service->provider_id,
                'service_id'  => $service->id,
                'status'      => 'booked',
                'starts_at'   => $start,
                'ends_at'     => $start->copy()->addMinutes($service->duration_minutes),
            ]);
        });

        $this->notifyBoth($appointment, 'booked');

        return (new AppointmentResource($appointment->load(['service', 'customer', 'provider'])))
            ->response()->setStatusCode(201);
    }

    // Reschedule: PATCH /appointments/{id} { starts_at }
    public function update(BookAppointmentRequest $request, Appointment $appointment)
    {
        Gate::authorize('reschedule', $appointment);
        abort_unless($appointment->status === 'booked' && $appointment->starts_at->isFuture(), 422, 'This appointment can no longer be changed.');

        $start = Carbon::createFromFormat('Y-m-d H:i', $request->input('starts_at'));

        $this->bookSafely($appointment->service, $start, function () use ($appointment, $start) {
            $appointment->update([
                'starts_at' => $start,
                'ends_at' => $start->copy()->addMinutes($appointment->service->duration_minutes),
                'reminder_sent_at' => null, // new time -> new reminder
            ]);
        }, $appointment->id);

        $this->notifyBoth($appointment, 'rescheduled');

        return new AppointmentResource($appointment->load(['service', 'customer', 'provider']));
    }

    // POST /appointments/{id}/cancel
    public function cancel(Appointment $appointment)
    {
        Gate::authorize('cancel', $appointment);
        abort_unless($appointment->status === 'booked', 422, 'Already cancelled.');

        $appointment->update(['status' => 'cancelled']);
        $this->notifyBoth($appointment, 'cancelled');

        return new AppointmentResource($appointment->load(['service', 'customer', 'provider']));
    }

    /**
     * Check the slot and write inside one transaction, locking the provider row so two
     * customers can't grab the same slot at the same moment.
     */
    private function bookSafely(Service $service, Carbon $start, callable $write, ?int $ignoreId = null)
    {
        return DB::transaction(function () use ($service, $start, $write, $ignoreId) {
            User::whereKey($service->provider_id)->lockForUpdate()->first();

            if (! $this->slots->isAvailable($service, $start, $ignoreId)) {
                throw ValidationException::withMessages(['starts_at' => ['That time slot is not available.']]);
            }

            return $write();
        });
    }

    private function notifyBoth(Appointment $a, string $kind): void
    {
        $a->customer->notify(new AppointmentNotification($a, $kind));
        $a->provider->notify(new AppointmentNotification($a, $kind));
    }
}
