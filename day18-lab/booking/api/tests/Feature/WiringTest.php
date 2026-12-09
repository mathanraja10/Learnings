<?php

namespace Tests\Feature;

use App\Models\Service;
use App\Models\User;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\UploadedFile;
use Illuminate\Support\Facades\Storage;
use Tests\TestCase;

// Day 21: what the React app needs from the API — CORS, pagination meta, file uploads.
class WiringTest extends TestCase
{
    use RefreshDatabase;

    private User $provider;

    protected function setUp(): void
    {
        parent::setUp();
        Storage::fake('public');
        $this->provider = User::factory()->create(['role' => 'provider']);
    }

    public function test_cors_preflight_allows_the_react_origin(): void
    {
        $this->call('OPTIONS', '/api/services', [], [], [], [
            'HTTP_ORIGIN' => 'http://localhost:5173',
            'HTTP_ACCESS_CONTROL_REQUEST_METHOD' => 'POST',
            'HTTP_ACCESS_CONTROL_REQUEST_HEADERS' => 'authorization,content-type',
        ])->assertNoContent()
          ->assertHeader('Access-Control-Allow-Origin', 'http://localhost:5173');
    }

    public function test_cors_does_not_allow_other_origins(): void
    {
        $this->getJson('/api/services', ['Origin' => 'http://evil.example'])
            ->assertHeaderMissing('Access-Control-Allow-Origin');
    }

    public function test_services_are_paginated_with_meta_and_search(): void
    {
        Service::factory()->count(8)->create(['provider_id' => $this->provider->id]);
        Service::factory()->create(['provider_id' => $this->provider->id, 'name' => 'Zebra grooming']);

        $page2 = $this->getJson('/api/services?per_page=4&page=2')->assertOk();
        $page2->assertJsonPath('meta.current_page', 2)
              ->assertJsonPath('meta.per_page', 4)
              ->assertJsonPath('meta.total', 9)
              ->assertJsonPath('meta.last_page', 3)
              ->assertJsonCount(4, 'data')
              ->assertJsonStructure(['links' => ['first', 'prev', 'next', 'last']]);

        $this->getJson('/api/services?search=zebra')->assertJsonPath('meta.total', 1);
        $this->getJson('/api/services?per_page=9999')->assertJsonPath('meta.per_page', 24); // capped
    }

    public function test_appointments_paginate_only_when_asked(): void
    {
        $this->actingAs($this->provider, 'sanctum');
        $this->getJson('/api/appointments')->assertOk()->assertJsonMissingPath('meta');
        $this->getJson('/api/appointments?per_page=5')->assertOk()->assertJsonPath('meta.per_page', 5);
    }

    public function test_provider_can_create_a_service_with_an_image(): void
    {
        $res = $this->actingAs($this->provider, 'sanctum')->post('/api/services', [
            'name' => 'Eye test', 'duration_minutes' => 20, 'price' => 400,
            'image' => UploadedFile::fake()->image('eye.jpg', 600, 400),
        ], ['Accept' => 'application/json'])->assertCreated();

        $path = Service::first()->image;
        Storage::disk('public')->assertExists($path);
        $this->assertStringEndsWith('/storage/'.$path, $res->json('data.image_url'));
    }

    public function test_bad_uploads_are_rejected(): void
    {
        $this->actingAs($this->provider, 'sanctum');
        $base = ['name' => 'Eye test', 'duration_minutes' => 20, 'price' => 400];

        $this->post('/api/services', $base + ['image' => UploadedFile::fake()->create('virus.pdf', 10, 'application/pdf')], ['Accept' => 'application/json'])
            ->assertUnprocessable()->assertJsonValidationErrors('image');
        $this->post('/api/services', $base + ['image' => UploadedFile::fake()->image('huge.jpg')->size(3000)], ['Accept' => 'application/json'])
            ->assertUnprocessable()->assertJsonValidationErrors('image');
        $this->assertDatabaseCount('services', 0);
    }

    public function test_replacing_and_removing_an_image_deletes_the_old_file(): void
    {
        $service = Service::factory()->create(['provider_id' => $this->provider->id]);
        $this->actingAs($this->provider, 'sanctum');

        $this->post("/api/services/{$service->id}/image", ['image' => UploadedFile::fake()->image('a.png')], ['Accept' => 'application/json'])->assertOk();
        $first = $service->refresh()->image;
        Storage::disk('public')->assertExists($first);

        $this->post("/api/services/{$service->id}/image", ['image' => UploadedFile::fake()->image('b.png')], ['Accept' => 'application/json'])->assertOk();
        Storage::disk('public')->assertMissing($first);
        $second = $service->refresh()->image;

        $this->deleteJson("/api/services/{$service->id}/image")->assertOk()->assertJsonPath('data.image_url', null);
        Storage::disk('public')->assertMissing($second);
    }

    public function test_only_the_owner_can_change_an_image(): void
    {
        $service = Service::factory()->create(['provider_id' => $this->provider->id]);
        $other = User::factory()->create(['role' => 'provider']);

        $this->actingAs($other, 'sanctum')
            ->post("/api/services/{$service->id}/image", ['image' => UploadedFile::fake()->image('a.png')], ['Accept' => 'application/json'])
            ->assertForbidden();
    }
}
