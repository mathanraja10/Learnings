<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Factories\HasFactory;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\Relations\BelongsTo;
use Illuminate\Database\Eloquent\Relations\HasMany;

class Service extends Model
{
    use HasFactory;

    protected $fillable = ['provider_id', 'name', 'description', 'image', 'duration_minutes', 'price', 'active'];

    protected function casts(): array
    {
        return ['active' => 'boolean'];
    }

    public function provider(): BelongsTo
    {
        return $this->belongsTo(User::class, 'provider_id');
    }

    // appointments that were rated; used for withAvg('reviews', 'rating')
    public function reviews(): HasMany
    {
        return $this->hasMany(Appointment::class)->whereNotNull('rating');
    }

    public function appointments(): HasMany
    {
        return $this->hasMany(Appointment::class);
    }
}
