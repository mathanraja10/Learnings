<?php

namespace Tests\Feature;

use App\Events\AppointmentChanged;
use App\Events\SlotsChanged;
use App\Models\Appointment;
use App\Models\Availability;
use App\Models\Service;
use App\Models\User;
use Carbon\Carbon;
use Illuminate\Broadcasting\BroadcastManager;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\Notification;
use Tests\TestCase;

// Realtime layer: what gets broadcast, to whom, and that a broken socket server never breaks booking.
class RealtimeTest extends TestCase
{
    use RefreshDatabase;

    private Service $service;
    private User $provider;
    private User $customer;

    protected function setUp(): void
    {
        parent::setUp();
        Carbon::setTestNow('2026-12-07 08:00:00');
        Notification::fake();
        $this->provider = User::factory()->create(['role' => 'provider']);
        $this->service = Service::factory()->create(['provider_id' => $this->provider->id, 'duration_minutes' => 30]);
        Availability::factory()->create(['provider_id' => $this->provider->id, 'day_of_week' => 1, 'start_time' => '09:00', 'end_time' => '11:00']);
        $this->customer = User::factory()->create(['role' => 'customer']);
    }

    private function book(string $at = '2026-12-14 09:00', ?string $notes = null)
    {
        return $this->actingAs($this->customer, 'sanctum')->postJson('/api/appointments', ['service_id' => $this->service->id, 'starts_at' => $at, 'notes' => $notes]);
    }

    public function test_booking_broadcasts_to_both_people_and_to_the_service_slots(): void
    {
        Event::fake([AppointmentChanged::class, SlotsChanged::class]);
        $this->book()->assertCreated();

        Event::assertDispatched(AppointmentChanged::class, function ($e) {
            $channels = collect($e->broadcastOn())->map(fn ($c) => $c->name)->all();
            return $e->action === 'booked'
                && $channels === ['private-App.Models.User.'.$this->customer->id, 'private-App.Models.User.'.$this->provider->id];
        });
        Event::assertDispatched(SlotsChanged::class, fn ($e) => $e->serviceId === $this->service->id && $e->dates === ['2026-12-14']);
    }

    public function test_reschedule_and_cancel_broadcast_the_old_and_new_dates(): void
    {
        $id = $this->book()->json('data.id');
        Event::fake([AppointmentChanged::class, SlotsChanged::class]);

        $this->actingAs($this->customer, 'sanctum')->patchJson("/api/appointments/$id", ['starts_at' => '2026-12-14 10:00'])->assertOk();
        $this->actingAs($this->provider, 'sanctum')->postJson("/api/appointments/$id/cancel")->assertOk();

        Event::assertDispatched(AppointmentChanged::class, fn ($e) => $e->action === 'rescheduled');
        Event::assertDispatched(AppointmentChanged::class, fn ($e) => $e->action === 'cancelled' && $e->by === $this->provider->name);
        Event::assertDispatchedTimes(SlotsChanged::class, 2);
    }

    public function test_payload_has_the_appointment_but_the_public_event_has_no_personal_data(): void
    {
        $this->book('2026-12-14 09:30', 'Bring my X-ray');
        $appointment = Appointment::first();

        $private = (new AppointmentChanged($appointment, 'booked', 'Ann'))->broadcastWith();
        $this->assertSame('Bring my X-ray', $private['appointment']['notes']);
        $this->assertSame($this->customer->name, $private['appointment']['customer']);

        $public = (new SlotsChanged($this->service->id, ['2026-12-14', '2026-12-14']))->broadcastWith();
        $this->assertSame(['service_id' => $this->service->id, 'dates' => ['2026-12-14']], $public);
    }

    public function test_a_dead_socket_server_does_not_break_booking(): void
    {
        // point Reverb at a port nobody listens on: the real broadcast attempt fails, booking must still succeed
        config(['broadcasting.default' => 'reverb', 'broadcasting.connections.reverb.key' => 'k', 'broadcasting.connections.reverb.secret' => 's',
                'broadcasting.connections.reverb.app_id' => 'a', 'broadcasting.connections.reverb.options' => ['host' => '127.0.0.1', 'port' => 1, 'scheme' => 'http', 'useTLS' => false]]);
        app(BroadcastManager::class)->purge('reverb');
        $this->book()->assertCreated();
        $this->assertDatabaseCount('appointments', 1);
    }

    public function test_private_channel_only_authorises_its_owner(): void
    {
        config(['broadcasting.default' => 'reverb', 'broadcasting.connections.reverb.key' => 'k', 'broadcasting.connections.reverb.secret' => 's', 'broadcasting.connections.reverb.app_id' => 'a']);
        app(BroadcastManager::class)->purge('reverb');
        require base_path('routes/channels.php');   // channel rules live on the driver instance that was current at boot
        $post = fn (User $as, User $for) => $this->actingAs($as, 'sanctum')->postJson('/api/broadcasting/auth', [
            'socket_id' => '1234.5678', 'channel_name' => 'private-App.Models.User.'.$for->id,
        ]);

        $post($this->customer, $this->customer)->assertOk()->assertJsonStructure(['auth']);
        $post($this->customer, $this->provider)->assertForbidden();
        $this->app['auth']->forgetGuards();
        $this->postJson('/api/broadcasting/auth', ['socket_id' => '1.2', 'channel_name' => 'private-App.Models.User.1'])->assertUnauthorized();
    }

    public function test_review_flow_and_service_rating(): void
    {
        $id = $this->book()->json('data.id');
        $url = "/api/appointments/$id/review";

        $this->actingAs($this->customer, 'sanctum')->postJson($url, ['rating' => 5])->assertStatus(422);   // not taken place yet

        Carbon::setTestNow('2026-12-14 12:00:00');
        $this->actingAs($this->provider, 'sanctum')->postJson($url, ['rating' => 5])->assertForbidden();
        $this->actingAs($this->customer, 'sanctum')->postJson($url, ['rating' => 9])->assertStatus(422);
        $this->actingAs($this->customer, 'sanctum')->postJson($url, ['rating' => 4, 'review' => 'Quick and friendly'])
            ->assertOk()->assertJsonPath('data.rating', 4)->assertJsonPath('data.can_review', false);
        $this->actingAs($this->customer, 'sanctum')->postJson($url, ['rating' => 5])->assertStatus(422);   // only once

        $this->getJson('/api/services/'.$this->service->id)->assertJsonPath('data.rating', 4)->assertJsonPath('data.reviews', 1);
    }
}
