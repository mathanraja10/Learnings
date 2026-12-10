<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Builder;
use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;

class Appointment extends Model
{
    use HasFactory;

    protected $fillable = ['customer_id', 'provider_id', 'service_id', 'starts_at', 'ends_at', 'status', 'notes', 'rating', 'review', 'reminder_sent_at'];

    protected function casts(): array
    {
        return ['starts_at' => 'datetime', 'ends_at' => 'datetime', 'reminder_sent_at' => 'datetime'];
    }

    public function customer(): BelongsTo { return $this->belongsTo(User::class, 'customer_id'); }
    public function provider(): BelongsTo { return $this->belongsTo(User::class, 'provider_id'); }
    public function service(): BelongsTo  { return $this->belongsTo(Service::class); }

    // query scopes: Appointment::active()->upcoming()
    public function scopeActive(Builder $q): void   { $q->where('status', 'booked'); }
    public function scopeUpcoming(Builder $q): void { $q->where('starts_at', '>=', now()); }
}
