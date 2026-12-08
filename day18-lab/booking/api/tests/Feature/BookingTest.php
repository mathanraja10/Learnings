<?php

namespace Tests\Feature;

use App\Jobs\SendAppointmentReminder;
use App\Models\Appointment;
use App\Models\Availability;
use App\Models\Service;
use App\Models\User;
use App\Notifications\AppointmentNotification;
use Carbon\Carbon;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Notification;
use Tests\TestCase;

class BookingTest extends TestCase
{
    use RefreshDatabase;

    private Service $service;
    private User $customer;

    protected function setUp(): void
    {
        parent::setUp();
        Carbon::setTestNow('2026-12-07 08:00:00'); // a Monday
        Notification::fake();

        $provider = User::factory()->create(['role' => 'provider']);
        $this->service = Service::factory()->create(['provider_id' => $provider->id, 'duration_minutes' => 30]);
        Availability::factory()->create(['provider_id' => $provider->id, 'day_of_week' => 1, 'start_time' => '09:00', 'end_time' => '11:00']);
        $this->customer = User::factory()->create(['role' => 'customer']);
    }

    private function book(User $as, string $at, ?Service $service = null)
    {
        return $this->actingAs($as, 'sanctum')->postJson('/api/appointments', [
            'service_id' => ($service ?? $this->service)->id, 'starts_at' => $at,
        ]);
    }

    public function test_register_and_login(): void
    {
        $this->postJson('/api/register', ['name' => 'Ann', 'email' => 'a@x.com', 'password' => 'secret1', 'role' => 'customer'])
            ->assertCreated()->assertJsonStructure(['token', 'user' => ['id', 'role']]);
        $this->postJson('/api/register', ['name' => 'Ann', 'email' => 'a@x.com', 'password' => 'secret1', 'role' => 'admin'])
            ->assertStatus(422)->assertJsonValidationErrors(['email', 'role']);
        $this->postJson('/api/login', ['email' => 'a@x.com', 'password' => 'bad'])->assertStatus(422);
    }

    public function test_slots_are_generated_from_availability(): void
    {
        $res = $this->getJson("/api/services/{$this->service->id}/slots?date=2026-12-07")->assertOk();

        // 09:00-11:00 with 30 min service = 4 slots
        $this->assertSame(
            ['2026-12-07 09:00', '2026-12-07 09:30', '2026-12-07 10:00', '2026-12-07 10:30'],
            collect($res->json('data'))->pluck('starts_at')->all()
        );
        $this->getJson("/api/services/{$this->service->id}/slots?date=2026-12-08")->assertJsonCount(0, 'data'); // Tuesday: none
    }

    public function test_customer_can_book_and_both_sides_are_notified(): void
    {
        $this->book($this->customer, '2026-12-07 09:30')
            ->assertCreated()->assertJsonPath('data.status', 'booked')->assertJsonPath('data.ends_at', '2026-12-07 10:00');

        Notification::assertSentTo($this->customer, AppointmentNotification::class);
        Notification::assertSentTo($this->service->provider, AppointmentNotification::class);
    }

    public function test_double_booking_is_rejected_and_slot_shows_unavailable(): void
    {
        $this->book($this->customer, '2026-12-07 09:30')->assertCreated();

        $other = User::factory()->create();
        $this->book($other, '2026-12-07 09:30')->assertStatus(422)->assertJsonValidationErrors('starts_at');

        $slots = $this->getJson("/api/services/{$this->service->id}/slots?date=2026-12-07")->json('data');
        $this->assertFalse(collect($slots)->firstWhere('starts_at', '2026-12-07 09:30')['available']);
    }

    public function test_cannot_book_outside_working_hours_or_in_the_past(): void
    {
        $this->book($this->customer, '2026-12-07 15:00')->assertStatus(422);  // not in availability
        $this->book($this->customer, '2026-12-07 09:15')->assertStatus(422);  // not on a slot boundary
        $this->book($this->customer, '2026-12-06 09:00')->assertStatus(422);  // past
    }

    public function test_providers_cannot_book(): void
    {
        $this->book($this->service->provider, '2026-12-07 09:00')->assertForbidden();
    }

    public function test_reschedule_frees_old_slot_and_blocks_taken_one(): void
    {
        $id = $this->book($this->customer, '2026-12-07 09:00')->json('data.id');
        $other = User::factory()->create();
        $this->book($other, '2026-12-07 10:00')->assertCreated();

        $this->actingAs($this->customer, 'sanctum')->patchJson("/api/appointments/$id", ['starts_at' => '2026-12-07 10:00'])
            ->assertStatus(422); // taken by someone else

        $this->actingAs($this->customer, 'sanctum')->patchJson("/api/appointments/$id", ['starts_at' => '2026-12-07 09:30'])
            ->assertOk()->assertJsonPath('data.starts_at', '2026-12-07 09:30');

        $this->book($other, '2026-12-07 09:00')->assertCreated(); // old slot is free again
    }

    public function test_reschedule_to_overlapping_own_time_is_allowed(): void
    {
        $id = $this->book($this->customer, '2026-12-07 09:00')->json('data.id');
        $this->actingAs($this->customer, 'sanctum')->patchJson("/api/appointments/$id", ['starts_at' => '2026-12-07 09:00'])->assertOk();
    }

    public function test_cancel_permissions_and_slot_release(): void
    {
        $id = $this->book($this->customer, '2026-12-07 09:00')->json('data.id');
        $stranger = User::factory()->create();

        $this->actingAs($stranger, 'sanctum')->postJson("/api/appointments/$id/cancel")->assertForbidden();
        $this->actingAs($this->customer, 'sanctum')->postJson("/api/appointments/$id/cancel")
            ->assertOk()->assertJsonPath('data.status', 'cancelled');

        $this->book($stranger, '2026-12-07 09:00')->assertCreated();
    }

    public function test_history_filters(): void
    {
        Appointment::factory()->create(['customer_id' => $this->customer->id, 'starts_at' => '2026-12-20 10:00', 'ends_at' => '2026-12-20 10:30']);
        Appointment::factory()->create(['customer_id' => $this->customer->id, 'starts_at' => '2026-12-01 10:00', 'ends_at' => '2026-12-01 10:30']);
        Appointment::factory()->create(); // someone else's

        $this->actingAs($this->customer, 'sanctum');
        $this->getJson('/api/appointments')->assertJsonCount(2, 'data');
        $this->getJson('/api/appointments?when=upcoming')->assertJsonCount(1, 'data');
        $this->getJson('/api/appointments?when=past')->assertJsonCount(1, 'data');
    }

    public function test_provider_manages_own_services_only(): void
    {
        $provider = $this->service->provider;
        $payload = ['name' => 'Massage', 'duration_minutes' => 60, 'price' => 1200];

        $this->actingAs($this->customer, 'sanctum')->postJson('/api/services', $payload)->assertForbidden();
        $this->actingAs($provider, 'sanctum')->postJson('/api/services', ['name' => 'x'])->assertStatus(422);
        $this->actingAs($provider, 'sanctum')->postJson('/api/services', $payload)->assertCreated()->assertJsonPath('data.active', true);

        $otherProvider = User::factory()->create(['role' => 'provider']);
        $this->actingAs($otherProvider, 'sanctum')->putJson("/api/services/{$this->service->id}", $payload)->assertForbidden();
        $this->actingAs($provider, 'sanctum')->deleteJson("/api/services/{$this->service->id}")->assertNoContent();
    }

    public function test_provider_replaces_weekly_availability(): void
    {
        $this->actingAs($this->service->provider, 'sanctum')->putJson('/api/availability', ['slots' => [
            ['day_of_week' => 2, 'start_time' => '10:00', 'end_time' => '12:00'],
        ]])->assertOk()->assertJsonCount(1, 'data');

        $this->actingAs($this->service->provider, 'sanctum')->putJson('/api/availability', ['slots' => [
            ['day_of_week' => 2, 'start_time' => '12:00', 'end_time' => '10:00'],
        ]])->assertStatus(422);
    }

    public function test_reminder_command_queues_jobs_for_upcoming_only_once(): void
    {
        Bus::fake();
        $soon = Appointment::factory()->create(['starts_at' => '2026-12-07 18:00', 'ends_at' => '2026-12-07 18:30']);
        Appointment::factory()->create(['starts_at' => '2026-12-12 18:00', 'ends_at' => '2026-12-12 18:30']); // too far
        Appointment::factory()->create(['starts_at' => '2026-12-07 19:00', 'ends_at' => '2026-12-07 19:30', 'status' => 'cancelled']);

        $this->artisan('appointments:send-reminders')->expectsOutput('Queued 1 reminder(s).')->assertSuccessful();
        Bus::assertDispatched(SendAppointmentReminder::class, 1);

        // the job itself notifies and marks the appointment
        (new SendAppointmentReminder($soon))->handle();
        Notification::assertSentTo($soon->customer, AppointmentNotification::class);
        $this->assertNotNull($soon->fresh()->reminder_sent_at);

        (new SendAppointmentReminder($soon))->handle(); // second run is a no-op
        Notification::assertSentToTimes($soon->customer, AppointmentNotification::class, 1);
    }
}
