<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::table('appointments', function (Blueprint $table) {
            $table->string('notes', 300)->nullable()->after('status');
            $table->unsignedTinyInteger('rating')->nullable()->after('notes');
            $table->string('review', 500)->nullable()->after('rating');
        });
    }

    public function down(): void
    {
        Schema::table('appointments', fn (Blueprint $t) => $t->dropColumn(['notes', 'rating', 'review']));
    }
};
